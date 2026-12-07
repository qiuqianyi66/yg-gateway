package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/upstream"
)

// TestAppendPromptSkippedForDeepSeekHarness 网关 persona 对 coding agent 不追加。
//
// 依据（2026-12-02 真机流量复核）：
//   - DSH 937 条请求里 0 条命中 11128，append 对它的防误报价值为零；
//   - append 模式不删客户端原 system，跳过不增加指纹误报面；
//   - 网关 persona 是通用 chat 助手口径（要求"中间过程用英文"等），与 coding
//     agent 自带的项目规范/工具约定冲突，且白占约 400 token。
func TestAppendPromptSkippedForDeepSeekHarness(t *testing.T) {
	const persona = "GW-PERSONA-MARKER"
	oneAcct := func() *auth.Auth { return &auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999} }

	captureUpstream := func() (*upstream.Client, *[]byte) {
		var got []byte
		up := &upstream.Client{
			HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				got, _ = io.ReadAll(r.Body)
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sseOK)),
				}, nil
			})},
			ChatBaseCN:    "https://fake.example",
			BillingBaseCN: "https://fake.example",
		}
		return up, &got
	}

	const reqBody = `{"model":"cn:deepseek-v4.1-flash","stream":false,"messages":[{"role":"system","content":"DSH-OWN-SYSTEM"},{"role":"user","content":"hi"}]}`

	send := func(t *testing.T, h *Handler, ua string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(reqBody))
		req.Header.Set("User-Agent", ua)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("deepseek_harness 不追加 persona，保留原 system", func(t *testing.T) {
		up, got := captureUpstream()
		h := NewHandler(Config{Pool: testPoolWith(oneAcct()), Upstream: up, PromptMode: "append", PromptText: persona})
		rec := send(t, h, "deepseek-harness/0.2.2-rc.1 (win32; x64) node/24.21.0")
		if rec.Code != 200 {
			t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
		}
		s := string(*got)
		if strings.Contains(s, persona) {
			t.Errorf("DSH 请求不应被追加网关 persona")
		}
		if !strings.Contains(s, "DSH-OWN-SYSTEM") {
			t.Errorf("DSH 原始 system 必须逐字保留")
		}
	})

	t.Run("非 DSH 客户端仍然追加", func(t *testing.T) {
		up, got := captureUpstream()
		h := NewHandler(Config{Pool: testPoolWith(oneAcct()), Upstream: up, PromptMode: "append", PromptText: persona})
		rec := send(t, h, "curl/8.5.0")
		if rec.Code != 200 {
			t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
		}
		s := string(*got)
		if !strings.Contains(s, persona) {
			t.Errorf("非 DSH 请求应被追加网关 persona")
		}
		if !strings.Contains(s, "DSH-OWN-SYSTEM") {
			t.Errorf("append 模式必须保留客户端原 system")
		}
	})
}
