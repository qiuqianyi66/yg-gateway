package metrics

import (
	"strings"
	"testing"
)

// TestTokenLedgerAggregates 同一 agent 多次请求累加；不同 agent 分开。
func TestTokenLedgerAggregates(t *testing.T) {
	l := NewTokenLedger()
	l.Record("claude-code", 100, 60, 40, true)
	l.Record("claude-code", 200, 150, 50, true)
	l.Record("codex", 50, 0, 50, true)

	rows := l.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows=%d want 2: %+v", len(rows), rows)
	}
	if rows[0].Agent != "claude-code" || rows[1].Agent != "codex" {
		t.Fatalf("排序不稳定：%+v", rows)
	}
	s := rows[0].Stat
	if s.Requests != 2 || s.Prompt != 300 || s.Hit != 210 || s.Miss != 90 {
		t.Errorf("claude-code = %+v want req=2 prompt=300 hit=210 miss=90", s)
	}
}

// TestTokenLedgerUnknownMissNotZero 上游没给 miss 时只加 unknown 计数，miss 保持 0
// （未知 ≠ 0：写 0 会让「命中率」变成 100%）。
func TestTokenLedgerUnknownMissNotZero(t *testing.T) {
	l := NewTokenLedger()
	l.Record("", 80, 0, 0, false)
	rows := l.Snapshot()
	if len(rows) != 1 || rows[0].Agent != TokenUnknownAgent {
		t.Fatalf("空 agent 应落 unknown 桶：%+v", rows)
	}
	s := rows[0].Stat
	if s.Miss != 0 || s.MissUnknown != 1 {
		t.Errorf("miss/unknown = %d/%d want 0/1", s.Miss, s.MissUnknown)
	}
}

// TestTokenLedgerDimCap 维度超上限后并入 unknown，不无限增长（防伪造 UA 打爆内存）。
func TestTokenLedgerDimCap(t *testing.T) {
	l := NewTokenLedger()
	for i := 0; i < tokenMaxDims+10; i++ {
		l.Record(string(rune('a'+i%26))+string(rune('a'+i/26)), 1, 0, 0, true)
	}
	if got := len(l.Snapshot()); got > tokenMaxDims {
		t.Errorf("维度 = %d 超过上限 %d", got, tokenMaxDims)
	}
}

// TestTokenLedgerNilSafe 未注入（nil）时读写都不 panic（旧装配零回归）。
func TestTokenLedgerNilSafe(t *testing.T) {
	var l *TokenLedger
	l.Record("x", 1, 1, 0, true)
	if rows := l.Snapshot(); rows != nil {
		t.Errorf("nil 账本快照应为 nil: %+v", rows)
	}
	p := NewPrometheus()
	p.TokenLedger("gw_", nil)
	if p.String() != "" {
		t.Errorf("nil 账本不该输出样本: %q", p.String())
	}
}

// TestTokenLedgerExposition 暴露文本：样本带 agent 标签；miss 全未知的 agent
// **不出现** miss 样本。
func TestTokenLedgerExposition(t *testing.T) {
	l := NewTokenLedger()
	l.Record("claude-code", 100, 60, 40, true)
	l.Record("unknown-agent", 10, 0, 0, false)

	p := NewPrometheus()
	p.TokenLedger("gw_", l)
	out := p.String()

	for _, want := range []string{
		`gw_agent_prompt_tokens_total{agent="claude-code"} 100`,
		`gw_agent_cache_hit_tokens_total{agent="claude-code"} 60`,
		`gw_agent_cache_miss_tokens_total{agent="claude-code"} 40`,
		`gw_agent_cache_miss_unknown_total{agent="unknown-agent"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("缺样本 %q\n输出:\n%s", want, out)
		}
	}
	if strings.Contains(out, `gw_agent_cache_miss_tokens_total{agent="unknown-agent"}`) {
		t.Errorf("miss 未知的 agent 不该有 miss 样本（0 会被当真值）:\n%s", out)
	}
}
