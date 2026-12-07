// interpret.go 对话解读：把一条入站请求翻译成「这是什么任务、有什么风险、
// 建议怎么跑」。纯规则、零模型调用、零延迟、零成本。
//
// 为什么不让模型解读：多一次调用就多 3–10 秒延迟和一份费用，而"这条请求是
// 什么形态"对确定性规则足够敏感；语义摘要若确有需要，调用方可以拿着结果再问一次。
//
// 定位：只读观察，不改变主链路任何一个字节（透明代理底线）。
package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"regexp"

	"yg-gateway/internal/session"
)

// maxInterpretBody 解读端点的入站上限。与 MaxBodyBytes 取小值，避免另开一条
// 无上限通道。
const maxInterpretBody = 8 << 20 // 8 MiB

// Interpretation 一条请求的结构化解读。
type Interpretation struct {
	TaskType     string   `json:"task_type"`
	Confidence   string   `json:"confidence"`
	Signals      []string `json:"signals,omitempty"`
	MessageCount int      `json:"message_count"`
	UserTurns    int      `json:"user_turns"`
	ToolCount    int      `json:"tool_count"`
	ContextBytes int      `json:"context_bytes"`
	Recommended  string   `json:"recommended_model"`
	Risks        []string `json:"risks,omitempty"`
	Summary      string   `json:"summary"`
	// 以下由分类器（classifier.go，蒸馏自 magpie）在 auto 请求上填充；
	// 非 auto 请求或分类器关闭时为空。
	Intent         string `json:"intent,omitempty"`
	Difficulty     int    `json:"difficulty,omitempty"`
	ClassifySource string `json:"classify_source,omitempty"`
}

var (
	secretPattern = regexp.MustCompile(`sk-[A-Za-z0-9_\-]{16,}|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20,}`)
	roleUserRe    = regexp.MustCompile(`"role"\s*:\s*"user"`)
	injectPhrases = []string{
		"ignore previous", "ignore all previous", "ignore the above",
		"忽略之前", "忽略以上", "无视之前", "系统提示词", "system prompt",
	}
	codePhrases = []string{
		"```", "func ", "def ", "class ", "panic:", "stack trace",
		"compile error", "编译", "报错", "接口", "函数", "unit test", "单测",
	}
	analysisPhrases = []string{
		"分析", "对比", "统计", "表格", "数据", "占比", "趋势", "归因",
		"analyze", "compare", "statistics", "benchmark",
	}
)

// countHitsRaw 在若干原始字节段上统计命中 phrases 的条数（同一短语多段命中只算一次）。
// 零拷贝：不拼接 system + messages，避免对 3MiB 级请求做整段字符串分配。
func countHitsRaw(raws [][]byte, phrases []string) int {
	n := 0
	for _, p := range phrases {
		pb := []byte(p)
		for _, raw := range raws {
			if bytes.Contains(raw, pb) {
				n++
				break
			}
		}
	}
	return n
}

// interpret 纯函数：给定请求视图返回解读。不调模型、不读磁盘、零副作用。
func interpret(view *session.RequestView) Interpretation {
	out := Interpretation{
		MessageCount: len(view.Messages()),
		ToolCount:    len(view.Tools()),
		ContextBytes: contextBytes(view),
		Recommended:  pickAutoModel(view),
	}
	// 只取 system 与 messages 两段做信号扫描（tools 是结构化声明，不含自然语言意图）。
	raws := make([][]byte, 0, 2)
	totalLen := 0
	if r := view.Raw("system"); len(r) > 0 {
		raws = append(raws, r)
		totalLen += len(r)
	}
	if r := view.Raw("messages"); len(r) > 0 {
		raws = append(raws, r)
		totalLen += len(r)
	}
	for _, r := range raws {
		out.UserTurns += len(roleUserRe.FindAll(r, -1))
	}

	codeScore := countHitsRaw(raws, codePhrases)
	analysisScore := countHitsRaw(raws, analysisPhrases)
	switch {
	case out.ToolCount > 0 || codeScore >= 3:
		out.TaskType = "code_task"
	case analysisScore >= 2:
		out.TaskType = "analysis"
	case totalLen > 2000:
		out.TaskType = "long_text"
	default:
		out.TaskType = "chat"
	}

	// 置信度只由命中强度决定，避免把弱信号说成判定。
	switch {
	case out.ToolCount > 0 || codeScore >= 3 || analysisScore >= 3:
		out.Confidence = "high"
	case codeScore > 0 || analysisScore > 0:
		out.Confidence = "medium"
	default:
		out.Confidence = "low"
	}

	if codeScore > 0 {
		out.Signals = append(out.Signals, fmt.Sprintf("code_phrases:%d", codeScore))
	}
	if analysisScore > 0 {
		out.Signals = append(out.Signals, fmt.Sprintf("analysis_phrases:%d", analysisScore))
	}
	if out.ToolCount > 0 {
		out.Signals = append(out.Signals, fmt.Sprintf("tools:%d", out.ToolCount))
	}

	for _, raw := range raws {
		if secretPattern.Match(raw) {
			out.Risks = append(out.Risks, "疑似密钥明文（sk-/AKIA/ghp_），确认是否需要脱敏")
			break
		}
	}
	injectHit := ""
	for _, raw := range raws {
		lower := bytes.ToLower(raw)
		for _, p := range injectPhrases {
			if bytes.Contains(lower, []byte(p)) {
				injectHit = p
				break
			}
		}
		if injectHit != "" {
			break
		}
	}
	if injectHit != "" {
		out.Risks = append(out.Risks, "疑似提示词注入短语："+injectHit)
	}
	if out.ContextBytes > autoLongContextBytes {
		out.Risks = append(out.Risks, "上下文超过 3MiB，auto 会升档到 glm-5.3")
	}

	out.Summary = fmt.Sprintf("%d 条消息 / %d 轮用户 / %d 个工具 / %d 字节，判定为「%s」（%s），建议 %s",
		out.MessageCount, out.UserTurns, out.ToolCount, out.ContextBytes,
		taskTypeLabel(out.TaskType), out.Confidence, out.Recommended)
	return out
}

func taskTypeLabel(t string) string {
	switch t {
	case "code_task":
		return "代码任务"
	case "analysis":
		return "分析对比"
	case "long_text":
		return "长文处理"
	default:
		return "一般对话"
	}
}

// setInterpretHeaders 把解读摘要写进响应头（主链路自动执行，2026-12-03）。
//
// 为什么用头而不是响应体：体是 OpenAI 协议的形状，塞自定义字段会污染客户端
// 解析；头是标准扩展点，curl / 面板 / 编排层都能零成本读到。
func setInterpretHeaders(w http.ResponseWriter, it *Interpretation) {
	if it == nil {
		return
	}
	h := w.Header()
	h.Set("X-YG-Task-Type", it.TaskType)
	h.Set("X-YG-Confidence", it.Confidence)
	h.Set("X-YG-Recommended-Model", it.Recommended)
	if n := len(it.Risks); n > 0 {
		h.Set("X-YG-Risk-Count", fmt.Sprintf("%d", n))
	}
	if it.Intent != "" {
		h.Set("X-YG-Intent", it.Intent)
	}
	if it.Difficulty > 0 {
		h.Set("X-YG-Difficulty", fmt.Sprintf("%d", it.Difficulty))
	}
	if it.ClassifySource != "" {
		h.Set("X-YG-Classify-Source", it.ClassifySource)
	}
}

// interpretHandler 解读端点：POST /v1/interpret，body 与 chat/completions 同形。
func (h *Handler) interpret(w http.ResponseWriter, r *http.Request) {
	limit := int64(maxInterpretBody)
	if h.cfg.MaxBodyBytes > 0 && int64(h.cfg.MaxBodyBytes) < limit {
		limit = int64(h.cfg.MaxBodyBytes)
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "读取请求体失败"})
		return
	}
	if int64(len(body)) > limit {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "请求体超过上限"})
		return
	}
	view, ok := session.ParseRequestView(body)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON 对象"})
		return
	}
	writeJSON(w, http.StatusOK, interpret(&view))
}
