// provider_anthropic.go provider kind=anthropic 出站适配（F7）。
//
// 为什么需要它：部分免费渠道（如讯飞星辰）只开 Anthropic Messages 端点。网关内部
// 统一用 OpenAI chat 形状做路由/选号/降级，本文件负责两端翻译：
//
//	OpenAI chat 请求  →  Anthropic /v1/messages 请求
//	Anthropic 响应/SSE →  OpenAI chat 响应/SSE
//
// 与 anthropic.go 的区别：那个是**入站**（客户端说 Anthropic、上游是 OpenAI）；
// 这个是**出站**（客户端说 OpenAI、上游说 Anthropic）。两者都只做协议翻译，
// 不碰选号/熔断/用量归因（复用主链路）。
//
// 已知边界（不静默丢字段）：
//   - 只支持纯文本 content（string 或 [{type:text}]）；图片/工具调用返回 400 错误，
//     由轮转逻辑按 client 失败处置（不罚账号）。
//   - 不解析 Anthropic 的 tool_use / thinking 块（忽略，不假装转成 OpenAI tool_calls）。
package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/logfmt"
	"yg-gateway/internal/reqlog"
	"yg-gateway/internal/upstream"
	"yg-gateway/internal/usage"
)

// anthropicMessagesURL 已收口到 internal/upstream.AnthropicEndpoint（R6）。

type anthropicOutMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicOutReq struct {
	Model       string            `json:"model"`
	MaxTokens   int64             `json:"max_tokens"`
	System      string            `json:"system,omitempty"`
	Messages    []anthropicOutMsg `json:"messages"`
	Temperature *float64          `json:"temperature,omitempty"`
	TopP        *float64          `json:"top_p,omitempty"`
	Stream      bool              `json:"stream,omitempty"`
}

// transformOpenAIToAnthropic 把网关内部的 OpenAI chat body 翻成 Anthropic Messages。
func transformOpenAIToAnthropicRequest(body []byte, model string, stream bool) ([]byte, error) {
	var in struct {
		Model       string   `json:"model"`
		MaxTokens   int64    `json:"max_tokens"`
		Temperature *float64 `json:"temperature"`
		TopP        *float64 `json:"top_p"`
		Messages    []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	if model == "" {
		model = in.Model
	}
	if model == "" {
		return nil, fmt.Errorf("model 必填")
	}
	maxTokens := in.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096 // Anthropic 必填；与官方 SDK 常见默认一致
	}
	var system []string
	msgs := make([]anthropicOutMsg, 0, len(in.Messages))
	for _, m := range in.Messages {
		text, err := openAIContentText(m.Content)
		if err != nil {
			return nil, fmt.Errorf("messages[%s].content: %w", m.Role, err)
		}
		switch m.Role {
		case "system", "developer":
			if text != "" {
				system = append(system, text)
			}
			continue
		case "user", "assistant":
		default:
			return nil, fmt.Errorf("role %q 不支持（Anthropic 只有 user/assistant + system）", m.Role)
		}
		// Anthropic 要求 user/assistant 交替；连续同角色合并文本，避免 400。
		if n := len(msgs); n > 0 && msgs[n-1].Role == m.Role {
			msgs[n-1].Content += "\n" + text
			continue
		}
		msgs = append(msgs, anthropicOutMsg{Role: m.Role, Content: text})
	}
	if len(msgs) == 0 {
		return nil, fmt.Errorf("messages 不能为空")
	}
	out := anthropicOutReq{
		Model: model, MaxTokens: maxTokens, Messages: msgs, Stream: stream,
		System: strings.Join(system, "\n"), Temperature: in.Temperature, TopP: in.TopP,
	}
	return json.Marshal(out)
}

// openAIContentText 从 OpenAI content 提取纯文本；遇到非文本块明确报错。
func openAIContentText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("既不是字符串也不是内容块数组")
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type != "" && p.Type != "text" {
			return "", fmt.Errorf("块类型 %q 暂不支持（anthropic 出站只做纯文本）", p.Type)
		}
		b.WriteString(p.Text)
	}
	return b.String(), nil
}

type anthropicInResp struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

func anthropicFinishReason(stop string) string {
	switch stop {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "stop_sequence", "end_turn", "":
		return "stop"
	default:
		return "stop"
	}
}

// serveProviderAnthropic：kind=anthropic 的出站。返回 true = 已写完响应。
func (run *chatRun) serveProviderAnthropic(w http.ResponseWriter, r *http.Request, acct *auth.Auth, ep ProviderEndpoint, attemptStarted time.Time) bool {
	h := run.h
	st := run.st
	pid := acct.ProviderID()

	key := ep.APIKey
	fromRing := false
	if acct.APIKey != "" {
		key = acct.APIKey
	} else if len(ep.APIKeys) > 0 {
		k, ok := h.keyRing.pick(pid, ep.APIKeys, time.Now())
		if !ok {
			run.lastProviderFail = &providerFailure{Kind: pfClient, Reason: "all provider api keys cooling"}
			run.lastErr = &upstream.Error{Kind: upstream.ErrProvider, Status: http.StatusServiceUnavailable,
				Msg: "all provider api keys are cooling down"}
			return false
		}
		key, fromRing = k, true
	}

	reqBody, err := transformOpenAIToAnthropicRequest(run.outboundBody(), run.bareModel, run.peekStream)
	if err != nil {
		// 请求形状问题：写 400 就地终结，不换号重试（同一个 body 换号也一样），
		// 也不罚账号——这不是凭证/通道故障。
		log.Printf("[provider] 请求翻译失败 provider=%s acct=%s model=%s err=%v",
			pid, logfmt.Label(acct.UID, acct.Nickname), run.bareModel, err)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "anthropic provider request: "+err.Error())
		st.status = http.StatusBadRequest
		st.outcome = reqlog.OutcomeHTTPError
		return true
	}

	ctx, cancel := context.WithTimeout(r.Context(), providerCompatTimeout)
	defer cancel()
	aep := upstream.AnthropicEndpoint{BaseURL: ep.BaseURL, APIKey: key}
	resp, err := aep.Do(ctx, bytes.NewReader(reqBody), r.Header.Get("Accept"))
	if err != nil {
		run.lastProviderFail = &providerFailure{Kind: pfTransient, Reason: "transport"}
		if r.Context().Err() == nil {
			run.lastErr = &upstream.Error{Kind: upstream.ErrProvider, Status: http.StatusBadGateway,
				Msg: "anthropic provider outbound failed"}
		}
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// 忽略：错误 body 只用于日志/透传，读失败不改变「状态码已表达失败」。
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		ra, _ := upstream.ParseRetryAfter(resp.Header)
		pf := classifyProviderFailure(resp.StatusCode, string(b), ra)
		if fromRing && pf.Kind == pfCredential {
			h.keyRing.noteAuthFailure(key, time.Now())
			pf = &providerFailure{Kind: pfClient, Status: resp.StatusCode, Reason: "provider key rejected (cooled)"}
		}
		run.lastProviderFail = pf
		run.lastErr = &upstream.Error{Kind: upstream.ErrProvider, Status: resp.StatusCode, Msg: string(b)}
		log.Printf("[provider] anthropic 上游错误 provider=%s acct=%s model=%s status=%d verdict=%s body=%s",
			pid, logfmt.Label(acct.UID, acct.Nickname), run.bareModel, resp.StatusCode, pf.Kind,
			logfmt.Truncate(string(b), 200))
		return false
	}

	if run.peekStream {
		return run.streamAnthropicUpstream(w, r, resp, acct, key, pid)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("[provider] anthropic 响应读取失败 provider=%s acct=%s err=%v",
			pid, logfmt.Label(acct.UID, acct.Nickname), err)
		return false
	}
	var aresp anthropicInResp
	if err := json.Unmarshal(body, &aresp); err != nil {
		run.lastProviderFail = &providerFailure{Kind: pfTransient, Reason: "anthropic response parse"}
		run.lastErr = &upstream.Error{Kind: upstream.ErrProvider, Status: http.StatusBadGateway,
			Msg: "anthropic provider response is not JSON"}
		return false
	}
	var text strings.Builder
	for _, c := range aresp.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	oresp := map[string]any{
		"id":      "chatcmpl-" + aresp.ID,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   firstNonEmpty(aresp.Model, run.bareModel),
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": text.String()},
			"finish_reason": anthropicFinishReason(aresp.StopReason),
		}},
		"usage": map[string]int64{
			"prompt_tokens":     aresp.Usage.InputTokens,
			"completion_tokens": aresp.Usage.OutputTokens,
			"total_tokens":      aresp.Usage.InputTokens + aresp.Usage.OutputTokens,
		},
	}
	out, err := json.Marshal(oresp)
	if err != nil {
		run.lastProviderFail = &providerFailure{Kind: pfTransient, Reason: "openai response marshal"}
		run.lastErr = &upstream.Error{Kind: upstream.ErrProvider, Status: http.StatusInternalServerError, Msg: err.Error()}
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	st.status = http.StatusOK
	// 忽略：已写 200 头，客户端可能断连；写失败不改变本次已成功的上游结果。
	_, _ = w.Write(out)
	run.recordAnthropicUsage(pid, acct, aresp.Usage.InputTokens, aresp.Usage.OutputTokens)
	run.noteProviderSuccess(acct, run.sessKey)
	h.keyRing.noteOK(key)
	st.outcome = reqlog.OutcomeSuccess
	return true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (run *chatRun) recordAnthropicUsage(pid string, acct *auth.Auth, prompt, completion int64) {
	if run.h.cfg.Usage == nil || (prompt <= 0 && completion <= 0) {
		return
	}
	run.h.cfg.Usage.Add(time.Now(), pid, acct.UID, run.bareModel, usage.Delta{
		PromptTokens:     prompt,
		HasPromptTokens:  prompt > 0,
		CompletionTokens: completion,
		HasCompletion:    completion > 0,
		TotalTokens:      prompt + completion,
		HasTotal:         true,
		KeyID:            pid,
	}, true)
}

// anthropicPumpResult 一次 Anthropic SSE 泵送的结果。
type anthropicPumpResult struct {
	promptTokens     int64
	completionTokens int64
	stopReason       string
	model            string
	finished         bool
	errMsg           string
}

// pumpAnthropicStream 读 Anthropic SSE，边读边回调 emit（文本 delta）。
// 拆出独立函数：streamAnthropicUpstream 只负责响应头/终帧/记账，单函数长度可控。
func pumpAnthropicStream(resp *http.Response, emit func(text string) error) anthropicPumpResult {
	var res anthropicPumpResult
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var event string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
				Usage struct {
					InputTokens int64 `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Delta struct {
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		if event == "error" || (ev.Error != nil && ev.Error.Message != "") {
			res.errMsg = "anthropic stream error"
			if ev.Error != nil && ev.Error.Message != "" {
				res.errMsg = ev.Error.Message
			}
			return res
		}
		switch ev.Type {
		case "message_start":
			if ev.Message.Model != "" {
				res.model = ev.Message.Model
			}
			res.promptTokens = ev.Message.Usage.InputTokens
		case "content_block_delta":
			if ev.Delta.Text != "" {
				if err := emit(ev.Delta.Text); err != nil {
					res.errMsg = "client write failed"
					return res
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				res.stopReason = ev.Delta.StopReason
			}
			if ev.Usage.OutputTokens > 0 {
				res.completionTokens = ev.Usage.OutputTokens
			}
		case "message_stop":
			res.finished = true
		}
	}
	if err := sc.Err(); err != nil {
		res.errMsg = "read: " + err.Error()
	}
	return res
}

// streamAnthropicUpstream 把 Anthropic SSE 事件流翻成 OpenAI chat SSE。
func (run *chatRun) streamAnthropicUpstream(w http.ResponseWriter, r *http.Request, resp *http.Response, acct *auth.Auth, key, pid string) bool {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	run.st.status = http.StatusOK
	fw := newFlushWriter(w)
	id := "chatcmpl-" + reqlog.NewRequestID()
	model := run.bareModel
	sentRole := false

	emitChunk := func(delta map[string]any, finish string, usageObj map[string]int64) error {
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
		}
		if usageObj != nil {
			chunk["usage"] = usageObj
		}
		b, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		_, err = fw.Write([]byte("data: " + string(b) + "\n\n"))
		return err
	}

	res := pumpAnthropicStream(resp, func(text string) error {
		delta := map[string]any{"content": text}
		if !sentRole {
			delta["role"] = "assistant"
			sentRole = true
		}
		return emitChunk(delta, "", nil)
	})
	if res.model != "" {
		model = res.model
	}
	if res.errMsg != "" {
		// 忽略：流内错误帧写不出去通常意味着客户端已断开；此时已无响应可补救，
		// 不影响返回 false 让调用方按失败处置。
		b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": res.errMsg, "type": "stream_error"}})
		// 忽略：客户端可能已断开，写失败不影响返回 false 让调用方按失败处置。
		_, _ = fw.Write([]byte("data: " + string(b) + "\n\n"))
		log.Printf("[provider] anthropic 流失败 provider=%s acct=%s err=%s", pid, logfmt.Label(acct.UID, acct.Nickname), res.errMsg)
		return false
	}
	if !res.finished {
		// 上游没给 message_stop：不能伪装成正常结束，标记失败让调用方按失败处置。
		log.Printf("[provider] anthropic 流缺少 message_stop provider=%s acct=%s", pid, logfmt.Label(acct.UID, acct.Nickname))
		return false
	}
	usageObj := map[string]int64{
		"prompt_tokens":     res.promptTokens,
		"completion_tokens": res.completionTokens,
		"total_tokens":      res.promptTokens + res.completionTokens,
	}
	if err := emitChunk(map[string]any{}, anthropicFinishReason(res.stopReason), usageObj); err != nil {
		return false
	}
	if _, err := fw.Write([]byte("data: [DONE]\n\n")); err != nil {
		return false
	}
	run.recordAnthropicUsage(pid, acct, res.promptTokens, res.completionTokens)
	run.noteProviderSuccess(acct, run.sessKey)
	run.h.keyRing.noteOK(key)
	run.st.outcome = reqlog.OutcomeSuccess
	return true
}
