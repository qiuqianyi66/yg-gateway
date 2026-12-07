package server

import (
	"strings"
	"sync"
	"testing"

	"yg-gateway/internal/auth"
)

// TestOnModelBlockedHookFires 钉住 super-agent Stage 1 的事件出口：
// 当某模型在所有账号上冷却时，Config.OnModelBlocked 必须被调用一次，
// 且 detail 里带模型名与 reason。
func TestOnModelBlockedHookFires(t *testing.T) {
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999})
	p.BlockModelBackoff("u1", "glm-5.3", "11102 model [glm-5.3] service info not found")

	var mu sync.Mutex
	var calls []string
	h := NewHandler(Config{
		Pool: p,
		Upstream: newFakeUpstream(t, func(string) (int, string, bool) {
			// 不应该走到上游：模型级阻塞在选号阶段就返回。
			return 500, "unexpected upstream call", false
		}),
		OnModelBlocked: func(model, detail string) {
			mu.Lock()
			calls = append(calls, model+"|"+detail)
			mu.Unlock()
		},
	})

	rec := doChat(t, h, "", `{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 400 {
		t.Fatalf("status=%d want 400, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "model_unavailable") {
		t.Fatalf("响应应含 model_unavailable，body=%s", rec.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	// 单次 11102 与全池冷却都会触发（scope=single / scope=pool），去抖在 Trigger 层。
	if len(calls) < 1 {
		t.Fatalf("OnModelBlocked 至少应被调用 1 次，实际 %d 次: %v", len(calls), calls)
	}
	if !strings.HasPrefix(calls[0], "glm-5.3|") {
		t.Fatalf("model 参数应为 glm-5.3，实际 %q", calls[0])
	}
	if !strings.Contains(calls[0], "11102") {
		t.Fatalf("detail 应含 reason，实际 %q", calls[0])
	}
}

// TestOnModelBlockedHookNilIsSafe 钉住零值语义：不注册回调时行为与改造前一致。
func TestOnModelBlockedHookNilIsSafe(t *testing.T) {
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999})
	p.BlockModelBackoff("u1", "glm-5.3", "11102 model [glm-5.3] service info not found")
	h := NewHandler(Config{
		Pool: p,
		Upstream: newFakeUpstream(t, func(string) (int, string, bool) {
			return 500, "unexpected upstream call", false
		}),
	})
	rec := doChat(t, h, "", `{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 400 {
		t.Fatalf("status=%d want 400, body=%s", rec.Code, rec.Body.String())
	}
}
