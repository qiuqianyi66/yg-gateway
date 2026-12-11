// gemini.go Gemini 兼容入口（F1–F3）：/v1beta/models、:generateContent、
// :streamGenerateContent。
//
// 实现方式与 anthropic.go 同构：**协议翻译层**，把 Gemini 请求转成 OpenAI chat
// completions body，内存里调 chatCompletions，再把响应/SSE 转回 Gemini 形状。
// 这样选号、熔断、免费额度硬闸（F17）、降级重写全部复用主链路，不新增出站路径
// （R6：出站仍集中 internal/upstream）。
//
// 已支持：纯文本 contents（user/model → user/assistant）、systemInstruction、
// generationConfig.temperature / maxOutputTokens / topP、流式 SSE。
// 明确不支持（400 说明原因，不静默丢字段）：inlineData / fileData 多模态、
// functionCall / functionResponse（工具调用形状不同，等专门一刀）。
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

type geminiPart struct {
	Text string `json:"text,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerationConfig struct {
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens *int64   `json:"maxOutputTokens,omitempty"`
	TopP            *float64 `json:"topP,omitempty"`
}

type geminiReq struct {
	Contents          []geminiContent         `json:"contents"`
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiResp struct {
	Candidates    []geminiCandidate `json:"candidates"`
	UsageMetadata *geminiUsage      `json:"usageMetadata,omitempty"`
	ModelVersion  string            `json:"modelVersion,omitempty"`
}

type geminiCandidate struct {
	Content      geminiContent `json:"content"`
	FinishReason string        `json:"finishReason,omitempty"`
	Index        int           `json:"index"`
}

type geminiUsage struct {
	PromptTokenCount     int64 `json:"promptTokenCount"`
	CandidatesTokenCount int64 `json:"candidatesTokenCount"`
	TotalTokenCount      int64 `json:"totalTokenCount"`
}

// geminiModelAction 从 /v1beta/models/{model} 的 wildcard 里拆出模型名与动作。
// model 本身可能带 "models/" 前缀与 "cn:" 前缀，只按**已知动作后缀**裁剪，
// 不用 LastIndex(":")——那会把 "cn:glm-5.2" 拆坏。
func geminiModelAction(raw string) (model, action string) {
	m := strings.TrimPrefix(raw, "models/")
	switch {
	case strings.HasSuffix(m, ":streamGenerateContent"):
		return strings.TrimSuffix(m, ":streamGenerateContent"), "streamGenerateContent"
	case strings.HasSuffix(m, ":generateContent"):
		return strings.TrimSuffix(m, ":generateContent"), "generateContent"
	}
	return m, ""
}

// transformGeminiToOpenAI 把 Gemini 请求转成 OpenAI chat completions body。
func transformGeminiToOpenAI(model string, body []byte, stream bool) ([]byte, error) {
	var greq geminiReq
	if err := json.Unmarshal(body, &greq); err != nil {
		return nil, err
	}
	if strings.TrimSpace(model) == "" {
		return nil, errors.New("model 必填：路径应为 /v1beta/models/{model}:generateContent")
	}
	msgs := make([]map[string]string, 0, len(greq.Contents)+1)
	if greq.SystemInstruction != nil {
		if text := joinGeminiParts(greq.SystemInstruction.Parts); text != "" {
			msgs = append(msgs, map[string]string{"role": "system", "content": text})
		}
	}
	for _, c := range greq.Contents {
		role := c.Role
		switch role {
		case "model":
			role = "assistant"
		case "", "user":
			role = "user"
		default:
			return nil, fmt.Errorf("contents.role: 不支持 %q（Gemini 只允许 user / model）", c.Role)
		}
		msgs = append(msgs, map[string]string{"role": role, "content": joinGeminiParts(c.Parts)})
	}
	if len(msgs) == 0 {
		return nil, errors.New("contents 不能为空")
	}
	oreq := map[string]any{"model": model, "messages": msgs, "stream": stream}
	if gc := greq.GenerationConfig; gc != nil {
		if gc.Temperature != nil {
			oreq["temperature"] = *gc.Temperature
		}
		if gc.MaxOutputTokens != nil {
			oreq["max_tokens"] = *gc.MaxOutputTokens
		}
		if gc.TopP != nil {
			oreq["top_p"] = *gc.TopP
		}
	}
	return json.Marshal(oreq)
}

func joinGeminiParts(parts []geminiPart) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 {
		return parts[0].Text
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

// geminiFinishReason 把 OpenAI finish_reason 映射成 Gemini finishReason。
func geminiFinishReason(finish string) string {
	switch finish {
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	case "stop", "":
		return "STOP"
	default:
		return "OTHER"
	}
}

// geminiError 写 Google API 错误信封（{"error":{code,message,status}}）。
func geminiError(w http.ResponseWriter, status int, message string) {
	code := "INTERNAL"
	switch status {
	case http.StatusBadRequest:
		code = "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		code = "UNAUTHENTICATED"
	case http.StatusForbidden:
		code = "PERMISSION_DENIED"
	case http.StatusNotFound:
		code = "NOT_FOUND"
	case http.StatusTooManyRequests:
		code = "RESOURCE_EXHAUSTED"
	case http.StatusRequestEntityTooLarge:
		code = "INVALID_ARGUMENT"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// 忽略：错误信封写失败只说明客户端已断开，网关无补救动作，也不影响已完成的分类。
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": status, "message": message, "status": code},
	})
}

// geminiModels GET /v1beta/models：把 /v1/models 的同一份目录映射成 Gemini 形状。
// 只列 generateContent / streamGenerateContent —— 网关没有 embedContent 等能力，
// 谎报 supportedGenerationMethods 会让客户端把请求打到 404。
func (h *Handler) geminiModels(w http.ResponseWriter, r *http.Request) {
	realmFilter := strings.TrimSpace(r.URL.Query().Get("realm"))
	entries := h.appendProviderModels(h.modelList(realmFilter))
	models := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		id, _ := e["id"].(string)
		if id == "" {
			continue
		}
		models = append(models, map[string]any{
			"name":                       "models/" + id,
			"displayName":                id,
			"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
		})
	}
	w.Header().Set("Content-Type", "application/json")
	// 忽略：目录编码失败只影响本次响应，客户端会收到空体/断连；不改变任何状态。
	_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
}

// geminiGenerate POST /v1beta/models/{model}:generateContent|:streamGenerateContent
func (h *Handler) geminiGenerate(w http.ResponseWriter, r *http.Request) {
	model, action := geminiModelAction(r.PathValue("model"))
	if action == "" {
		geminiError(w, http.StatusNotFound, "unknown Gemini method: use :generateContent or :streamGenerateContent")
		return
	}
	var body []byte
	var err error
	if h.cfg.MaxBodyBytes > 0 {
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, h.cfg.MaxBodyBytes))
	} else {
		body, err = io.ReadAll(r.Body)
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			geminiError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds %d bytes", mbe.Limit))
			return
		}
		geminiError(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	stream := action == "streamGenerateContent" || r.URL.Query().Get("alt") == "sse"
	openAIBody, err := transformGeminiToOpenAI(model, body, stream)
	if err != nil {
		geminiError(w, http.StatusBadRequest, "transform: "+err.Error())
		return
	}
	internalReq := r.Clone(r.Context())
	internalReq.Body = io.NopCloser(bytes.NewReader(openAIBody))
	internalReq.Header.Set("Content-Type", "application/json")

	if stream {
		h.geminiStream(w, internalReq)
		return
	}
	buf := &bytes.Buffer{}
	iw := &interceptWriter{ResponseWriter: w, buf: buf}
	h.chatCompletions(iw, internalReq)
	if iw.status >= 400 {
		geminiError(w, iw.status, upstreamErrorMessage(iw.status, buf.Bytes()))
		return
	}
	var oresp openAICompletionResp
	if err := json.Unmarshal(buf.Bytes(), &oresp); err != nil {
		geminiError(w, http.StatusInternalServerError, "parse upstream response: "+err.Error())
		return
	}
	var text, finish string
	if len(oresp.Choices) > 0 {
		text, finish = oresp.Choices[0].Message.Content, oresp.Choices[0].FinishReason
	}
	resp := geminiResp{
		Candidates: []geminiCandidate{{
			Content:      geminiContent{Role: "model", Parts: []geminiPart{{Text: text}}},
			FinishReason: geminiFinishReason(finish),
			Index:        0,
		}},
		UsageMetadata: &geminiUsage{
			PromptTokenCount:     oresp.Usage.PromptTokens,
			CandidatesTokenCount: oresp.Usage.CompletionTokens,
			TotalTokenCount:      oresp.Usage.TotalTokens,
		},
		ModelVersion: oresp.Model,
	}
	w.Header().Set("Content-Type", "application/json")
	// 忽略：响应体编码失败等价于客户端断连，网关侧已完成转换，无状态可回滚。
	_ = json.NewEncoder(w).Encode(resp)
}

// geminiStream 把 OpenAI SSE 逐 chunk 转 Gemini SSE。延迟发送 200：首个正常
// chunk 到达前不发头，上游失败还能回真实 HTTP 状态；已开始流式后再出错只能
// 发流内 error 事件（Gemini 客户端按 SSE data JSON 解析）。
func (h *Handler) geminiStream(w http.ResponseWriter, r *http.Request) {
	gw := &geminiStreamWriter{ResponseWriter: w}
	h.chatCompletions(gw, r)
	flusher, _ := w.(http.Flusher)
	if gw.status >= http.StatusBadRequest || len(gw.errBody) > 0 {
		if !gw.started {
			geminiError(w, gw.status, upstreamErrorMessage(gw.status, gw.errBody))
			return
		}
		code := gw.status
		if code < http.StatusBadRequest {
			code = http.StatusInternalServerError
		}
		gw.emit(map[string]any{"error": map[string]any{
			"code": code, "message": upstreamErrorMessage(gw.status, gw.errBody), "status": "INTERNAL",
		}}, flusher)
		return
	}
	// 终帧：finishReason + usage（Gemini 客户端通常只在最后一帧读这两个字段）。
	gw.finish(flusher)
}

// finish 写终帧（正常收尾或流内 error 后不调用）。
func (gw *geminiStreamWriter) finish(f http.Flusher) {
	final := map[string]any{
		"candidates": []map[string]any{{
			"content":      map[string]any{"role": "model", "parts": []map[string]string{}},
			"finishReason": geminiFinishReason(gw.finishReason),
			"index":        0,
		}},
	}
	if gw.promptTokens > 0 || gw.completionTokens > 0 {
		final["usageMetadata"] = map[string]int64{
			"promptTokenCount":     gw.promptTokens,
			"candidatesTokenCount": gw.completionTokens,
			"totalTokenCount":      gw.promptTokens + gw.completionTokens,
		}
	}
	gw.emit(final, f)
}

type geminiStreamWriter struct {
	http.ResponseWriter
	flusher      http.Flusher
	lineBuf      bytes.Buffer
	started      bool
	done         bool
	status       int
	errBody      []byte
	finishReason string
	// usage
	promptTokens     int64
	completionTokens int64
}

func (gw *geminiStreamWriter) WriteHeader(code int) {
	gw.status = code
}

func (gw *geminiStreamWriter) Write(b []byte) (int, error) {
	if gw.status >= http.StatusBadRequest {
		gw.errBody = append(gw.errBody, b...)
		return len(b), nil
	}
	if gw.done {
		return len(b), nil
	}
	gw.lineBuf.Write(b)
	for {
		line, err := gw.lineBuf.ReadString('\n')
		if err != nil {
			gw.lineBuf.WriteString(line)
			break
		}
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			gw.done = true
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			gw.errBody = append(gw.errBody, []byte(chunk.Error.Message)...)
			gw.done = true
			break
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].FinishReason != "" {
			gw.finishReason = chunk.Choices[0].FinishReason
		}
		if chunk.Usage != nil {
			gw.promptTokens = chunk.Usage.PromptTokens
			gw.completionTokens = chunk.Usage.CompletionTokens
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			gw.emit(map[string]any{"candidates": []map[string]any{{
				"content": map[string]any{
					"role":  "model",
					"parts": []map[string]string{{"text": chunk.Choices[0].Delta.Content}},
				},
				"index": 0,
			}}}, gw.getFlusher())
		}
	}
	return len(b), nil
}

func (gw *geminiStreamWriter) getFlusher() http.Flusher {
	if gw.flusher != nil {
		return gw.flusher
	}
	gw.flusher, _ = gw.ResponseWriter.(http.Flusher)
	return gw.flusher
}

// emit 首次调用时才把 200 + SSE 头写出去（见 geminiStream 注释）。
func (gw *geminiStreamWriter) emit(v any, f http.Flusher) {
	if !gw.started {
		gw.started = true
		gw.Header().Set("Content-Type", "text/event-stream")
		gw.Header().Set("Cache-Control", "no-cache")
		gw.Header().Set("Connection", "keep-alive")
		gw.ResponseWriter.WriteHeader(http.StatusOK)
	}
	body, err := json.Marshal(v)
	if err != nil {
		log.Printf("WARN: [server] gemini stream marshal: %v", err)
		return
	}
	if _, err := gw.ResponseWriter.Write([]byte("data: " + string(body) + "\n\n")); err != nil {
		return
	}
	if f != nil {
		f.Flush()
	}
}
