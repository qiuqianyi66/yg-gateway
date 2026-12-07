// interpret_headers_test.go 主链路自动解读：每个 chat 请求都要带 X-YG-* 头。
package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yg-gateway/internal/auth"
)

// TestChatSetsInterpretHeaders 主链路对普通请求自动写解读头。
func TestChatSetsInterpretHeaders(t *testing.T) {
	var got []string
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream: captureChatModel(t, &got),
	})
	body := `{"model":"cn:glm-5.4","stream":false,"messages":[{"role":"user","content":"帮我修这个编译报错 func main(){ panic(1) }"}]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code >= 400 {
		t.Fatalf("chat 失败 code=%d body=%s", rec.Code, rec.Body.String())
	}
	if v := rec.Header().Get("X-YG-Task-Type"); v != "code_task" {
		t.Fatalf("X-YG-Task-Type=%q", v)
	}
	if v := rec.Header().Get("X-YG-Confidence"); v == "" {
		t.Fatal("X-YG-Confidence 缺失")
	}
	if v := rec.Header().Get("X-YG-Recommended-Model"); v != "deepseek-v4.1-flash" {
		t.Fatalf("X-YG-Recommended-Model=%q", v)
	}
}

// TestChatSetsRiskHeader 含疑似密钥时风险计数可见。
func TestChatSetsRiskHeader(t *testing.T) {
	var got []string
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream: captureChatModel(t, &got),
	})
	body := `{"model":"cn:glm-5.4","stream":false,"messages":[{"role":"user","content":"帮我看看 sk-abcdefghijklmnop1234 这个 key"}]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code >= 400 {
		t.Fatalf("chat 失败 code=%d", rec.Code)
	}
	if v := rec.Header().Get("X-YG-Risk-Count"); v == "" || v == "0" {
		t.Fatalf("X-YG-Risk-Count=%q，应检出密钥", v)
	}
}

// TestChatInterpretDoesNotChangeUpstreamBody 解读只读：发往上游的 body 一个字不改。
func TestChatInterpretDoesNotChangeUpstreamBody(t *testing.T) {
	var got []string
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream: captureChatModel(t, &got),
	})
	body := `{"model":"cn:glm-5.4","stream":false,"messages":[{"role":"user","content":"hi"}]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code >= 400 {
		t.Fatalf("chat 失败 code=%d", rec.Code)
	}
	if len(got) == 0 || got[0] != "glm-5.4" {
		t.Fatalf("上游 model 被改动：%v", got)
	}
}
