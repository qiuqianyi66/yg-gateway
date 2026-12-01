package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/reqlog"
)

func doChatIdem(t *testing.T, h *Handler, idemKey, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set(idemHdrKey, idemKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func idemHandler(t *testing.T, hits *int) *Handler {
	t.Helper()
	up := newFakeUpstream(t, func(authz string) (int, string, bool) {
		*hits++
		return 200, sseOK, true
	})
	return NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
}

// TestIdempotencyReplay 同 key 同 body：第二次不回上游、body 逐字节相同、带回放标记。
//
// 牙齿：删掉 chatCompletions 里的幂等分支 → 第二次仍打上游（hits=2、无标记）→ FAIL。
func TestIdempotencyReplay(t *testing.T) {
	hits := 0
	h := idemHandler(t, &hits)
	body := `{"model":"m","messages":[]}`

	first := doChatIdem(t, h, "k1", body)
	if first.Code != 200 {
		t.Fatalf("前置：首次应成功，got %d body=%s", first.Code, first.Body.String())
	}
	second := doChatIdem(t, h, "k1", body)
	if hits != 1 {
		t.Fatalf("上游命中 = %d want 1（第二次必须回放，不得重复计费）", hits)
	}
	if second.Code != 200 || second.Body.String() != first.Body.String() {
		t.Fatalf("回放 body 不一致：code=%d\nfirst=%s\nsecond=%s", second.Code, first.Body.String(), second.Body.String())
	}
	if second.Header().Get(idemHdrReplay) != "1" {
		t.Fatalf("回放响应缺 %s 头", idemHdrReplay)
	}
}

// TestIdempotencyConflict 同 key 不同 body → 400，且不打上游。
func TestIdempotencyConflict(t *testing.T) {
	hits := 0
	h := idemHandler(t, &hits)
	if rec := doChatIdem(t, h, "k2", `{"model":"m","messages":[]}`); rec.Code != 200 {
		t.Fatalf("前置首次应成功，got %d", rec.Code)
	}
	rec := doChatIdem(t, h, "k2", `{"model":"m","messages":[{"role":"user","content":"x"}]}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "idempotency_conflict") {
		t.Fatalf("同 key 异 body 应 400 idempotency_conflict，got %d body=%s", rec.Code, rec.Body.String())
	}
	if hits != 1 {
		t.Fatalf("冲突不得打上游，hits=%d", hits)
	}
}

// TestIdempotencyStreamIgnored 流式请求带 key 也不幂等（重放半截流比重做更糟）。
func TestIdempotencyStreamIgnored(t *testing.T) {
	hits := 0
	h := idemHandler(t, &hits)
	body := `{"model":"m","stream":true,"messages":[]}`
	doChatIdem(t, h, "k3", body)
	doChatIdem(t, h, "k3", body)
	if hits != 2 {
		t.Fatalf("流式必须忽略幂等键，hits=%d want 2", hits)
	}
}

// TestIdempotencyScopeIsolated 不同下游 Key 用同一字符串互不影响（作用域隔离）。
func TestIdempotencyScopeIsolated(t *testing.T) {
	s := newIdemStore()
	hash := idemHash([]byte("x"))
	if _, conflict, _ := s.begin("key:a", "same", hash); conflict {
		t.Fatal("首次登记不应冲突")
	}
	if _, conflict, _ := s.begin("key:b", "same", hash); conflict {
		t.Fatal("不同 Key 作用域不应互相冲突（否则 A 能读到 B 的响应）")
	}
}

// TestIdempotencyFailureNotCached 失败响应不落缓存：重试必须真的重做。
func TestIdempotencyFailureNotCached(t *testing.T) {
	s := newIdemStore()
	hash := idemHash([]byte("x"))
	s.begin("anon", "k", hash)
	s.finish("anon", "k", 502, []byte("bad"), "application/json")
	if _, _, inflight := s.begin("anon", "k", hash); inflight {
		t.Fatal("失败响应不应留 pending（否则重试被 409 挡死）")
	}
}
