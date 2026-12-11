package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/pool"
)

// F1：Gemini 请求 → OpenAI body 的翻译（文本 / system / 生成参数）。
func TestTransformGeminiToOpenAI(t *testing.T) {
	body := []byte(`{
		"systemInstruction":{"parts":[{"text":"你是助手"}]},
		"contents":[
			{"role":"user","parts":[{"text":"你好"}]},
			{"role":"model","parts":[{"text":"在"}]},
			{"role":"user","parts":[{"text":"继续"}]}
		],
		"generationConfig":{"temperature":0.2,"maxOutputTokens":128,"topP":0.9}
	}`)
	out, err := transformGeminiToOpenAI("glm-5.2", body, true)
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	var oreq struct {
		Model     string `json:"model"`
		Stream    bool   `json:"stream"`
		MaxTokens int64  `json:"max_tokens"`
		Messages  []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &oreq); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if oreq.Model != "glm-5.2" || !oreq.Stream || oreq.MaxTokens != 128 {
		t.Fatalf("model/stream/max_tokens = %q/%v/%d", oreq.Model, oreq.Stream, oreq.MaxTokens)
	}
	want := []struct{ role, text string }{
		{"system", "你是助手"}, {"user", "你好"}, {"assistant", "在"}, {"user", "继续"},
	}
	if len(oreq.Messages) != len(want) {
		t.Fatalf("messages=%d, want %d: %s", len(oreq.Messages), len(want), out)
	}
	for i, w := range want {
		if oreq.Messages[i].Role != w.role || oreq.Messages[i].Content != w.text {
			t.Errorf("message[%d]=%q/%q, want %q/%q", i, oreq.Messages[i].Role, oreq.Messages[i].Content, w.role, w.text)
		}
	}
}

func TestTransformGeminiRejectsBadInput(t *testing.T) {
	if _, err := transformGeminiToOpenAI("m", []byte(`{"contents":[]}`), false); err == nil {
		t.Fatal("empty contents must be rejected")
	}
	if _, err := transformGeminiToOpenAI("", []byte(`{"contents":[{"parts":[{"text":"x"}]}]}`), false); err == nil {
		t.Fatal("empty model must be rejected")
	}
	if _, err := transformGeminiToOpenAI("m", []byte(`{"contents":[{"role":"tool","parts":[{"text":"x"}]}]}`), false); err == nil {
		t.Fatal("unknown role must be rejected")
	}
}

// 路径解析：models/ 前缀与 cn: 前缀都不能拆坏。
func TestGeminiModelAction(t *testing.T) {
	cases := []struct{ in, model, action string }{
		{"glm-5.2:generateContent", "glm-5.2", "generateContent"},
		{"models/gemini-2.5-pro:streamGenerateContent", "gemini-2.5-pro", "streamGenerateContent"},
		{"models/cn:glm-5.2:generateContent", "cn:glm-5.2", "generateContent"},
		{"glm-5.2", "glm-5.2", ""},
	}
	for _, c := range cases {
		m, a := geminiModelAction(c.in)
		if m != c.model || a != c.action {
			t.Errorf("%q → %q/%q, want %q/%q", c.in, m, a, c.model, c.action)
		}
	}
}

// F3 精神：流式终帧必须带 finishReason=MAX_TOKENS 与 usage，不能只转发文本。
func TestGeminiStreamWriterConvertsSSE(t *testing.T) {
	rec := httptest.NewRecorder()
	gw := &geminiStreamWriter{ResponseWriter: rec}
	upstream := `data: {"choices":[{"delta":{"content":"你"},"finish_reason":""}]}` + "\n\n" +
		`data: {"choices":[{"delta":{"content":"好"},"finish_reason":"length"}],"usage":{"prompt_tokens":5,"completion_tokens":9}}` + "\n\n" +
		`data: [DONE]` + "\n\n"
	if _, err := gw.Write([]byte(upstream)); err != nil {
		t.Fatalf("write: %v", err)
	}
	gw.finish(nil)
	out := rec.Body.String()
	if !strings.Contains(out, `"text":"你"`) || !strings.Contains(out, `"text":"好"`) {
		t.Fatalf("deltas missing: %s", out)
	}
	if !strings.Contains(out, `"finishReason":"MAX_TOKENS"`) {
		t.Fatalf("finish reason not mapped: %s", out)
	}
	if !strings.Contains(out, `"totalTokenCount":14`) {
		t.Fatalf("usage missing: %s", out)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type=%q", ct)
	}
}

// 路由级：Gemini 非流式请求必须真的走 provider 出站并转回 Gemini 信封。
func TestGeminiGenerateRouteNonStream(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"ark-model","choices":[{"message":{"content":"你好"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer up.Close()
	p := pool.New("")
	p.Add(&auth.Auth{UID: "provider:ark", Provider: "ark", APIKey: "sk-ark"})
	p.SetProviderOfModel(func(m string) (string, bool) {
		if m == "ark-model" {
			return "ark", true
		}
		return "", false
	})
	h := NewHandler(Config{
		Pool:      p,
		Providers: map[string]ProviderEndpoint{"ark": {BaseURL: up.URL, APIKey: "sk-ark", Enabled: true, Models: []string{"ark-model"}}},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/ark-model:generateContent",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp geminiResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse: %v body=%s", err, rec.Body.String())
	}
	if len(resp.Candidates) != 1 || len(resp.Candidates[0].Content.Parts) != 1 ||
		resp.Candidates[0].Content.Parts[0].Text != "你好" {
		t.Fatalf("candidate text lost: %s", rec.Body.String())
	}
	if resp.Candidates[0].FinishReason != "STOP" {
		t.Fatalf("finishReason=%q", resp.Candidates[0].FinishReason)
	}
	if resp.UsageMetadata == nil || resp.UsageMetadata.TotalTokenCount != 5 {
		t.Fatalf("usage lost: %s", rec.Body.String())
	}
}

// 路由级：未知动作 404、未支持的 role 400（Google 错误信封，不是 OpenAI 信封）。
func TestGeminiGenerateRouteErrors(t *testing.T) {
	h := NewHandler(Config{Pool: pool.New("")})
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/glm:embedContent", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"status":"NOT_FOUND"`) {
		t.Fatalf("unknown action: status=%d body=%s", rec.Code, rec.Body.String())
	}
	req2 := httptest.NewRequest(http.MethodPost, "/v1beta/models/glm:generateContent",
		strings.NewReader(`{"contents":[{"role":"tool","parts":[{"text":"x"}]}]}`))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest || !strings.Contains(rec2.Body.String(), `"status":"INVALID_ARGUMENT"`) {
		t.Fatalf("bad role: status=%d body=%s", rec2.Code, rec2.Body.String())
	}
}

// 路由级：/v1beta/models 暴露 provider 模型与 Gemini 方法表。
func TestGeminiModelsRoute(t *testing.T) {
	h := NewHandler(Config{
		Pool: pool.New(""),
		Providers: map[string]ProviderEndpoint{"zhipu": {
			Enabled: true,
			Models:  []string{"glm-4.7-flash"},
			Free:    &ProviderFreeSpec{Form: "A", ResetKind: "none"},
		}},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1beta/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Models []struct {
			Name   string   `json:"name"`
			Method []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("parse: %v body=%s", err, rec.Body.String())
	}
	found := false
	for _, m := range out.Models {
		if m.Name == "models/glm-4.7-flash" {
			found = true
			if len(m.Method) != 2 {
				t.Fatalf("methods=%v", m.Method)
			}
		}
	}
	if !found {
		t.Fatalf("provider model missing: %s", rec.Body.String())
	}
}

// 路由级：Gemini 流式请求转回 SSE，终帧带 finishReason/usage。
func TestGeminiGenerateRouteStream(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"你"},"finish_reason":""}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"好"},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer up.Close()
	p := pool.New("")
	p.Add(&auth.Auth{UID: "provider:ark", Provider: "ark", APIKey: "sk-ark"})
	p.SetProviderOfModel(func(m string) (string, bool) { return "ark", m == "ark-model" })
	h := NewHandler(Config{
		Pool:      p,
		Providers: map[string]ProviderEndpoint{"ark": {BaseURL: up.URL, APIKey: "sk-ark", Enabled: true, Models: []string{"ark-model"}}},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/ark-model:streamGenerateContent?alt=sse",
		strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"text":"你"`) || !strings.Contains(body, `"text":"好"`) {
		t.Fatalf("deltas missing: %s", body)
	}
	if !strings.Contains(body, `"finishReason":"MAX_TOKENS"`) || !strings.Contains(body, `"totalTokenCount":7`) {
		t.Fatalf("tail missing: %s", body)
	}
}

func TestGeminiFinishReason(t *testing.T) {
	cases := map[string]string{"stop": "STOP", "": "STOP", "length": "MAX_TOKENS",
		"content_filter": "SAFETY", "tool_calls": "OTHER"}
	for in, want := range cases {
		if got := geminiFinishReason(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestGeminiStreamWriterBuffersErrorBeforeStart(t *testing.T) {
	rec := httptest.NewRecorder()
	gw := &geminiStreamWriter{ResponseWriter: rec}
	gw.WriteHeader(400)
	gw.Write([]byte(`{"error":{"message":"bad model","code":"model_not_found"}}`))
	if gw.started {
		t.Fatal("must not start SSE before knowing upstream status")
	}
	if gw.status != 400 || !strings.Contains(string(gw.errBody), "bad model") {
		t.Fatalf("status=%d body=%s", gw.status, gw.errBody)
	}
}
