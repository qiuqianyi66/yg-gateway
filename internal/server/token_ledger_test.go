package server

import (
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/metrics"
	"yg-gateway/internal/reqlog"
)

// TestTokenLedgerRecordsChat P0 的唯一接线断言：一次 chat 完成后 token 必须进账本，
// 且 agent 维度取自 UA 分类（测试 UA 为空 → unknown 桶）。
//
// 牙齿：把 handler.go 收口 defer 里的 h.cfg.Tokens.Record(...) 删掉 → 快照为空 → FAIL。
func TestTokenLedgerRecordsChat(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseOK, true })
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999})
	led := metrics.NewTokenLedger()
	h := NewHandler(Config{
		Pool:       p,
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
		Tokens:     led,
	})

	rec := doChat(t, h, "", `{"model":"m","messages":[]}`)
	if rec.Code != 200 {
		t.Fatalf("前置：chat 应成功，got %d body=%s", rec.Code, rec.Body.String())
	}

	rows := led.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("账本行 = %+v want 恰好 1 行", rows)
	}
	if rows[0].Agent != metrics.TokenUnknownAgent {
		t.Errorf("agent = %q want unknown（没带 UA）", rows[0].Agent)
	}
	if rows[0].Stat.Requests != 1 {
		t.Errorf("requests = %d want 1", rows[0].Stat.Requests)
	}
	// sseOK 的 usage 带 prompt_tokens=1（同 logging_test 的口径）。
	if rows[0].Stat.Prompt != 1 {
		t.Errorf("prompt = %d want 1（来自上游 usage，不是估算）", rows[0].Stat.Prompt)
	}
}

// TestTokenLedgerNotWired 不注入账本时 handler 行为不变（零回归）。
func TestTokenLedgerNotWired(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseOK, true })
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	rec := doChat(t, h, "", `{"model":"m","messages":[]}`)
	if rec.Code != 200 {
		t.Fatalf("未注入账本不应影响请求，got %d", rec.Code)
	}
}
