package metrics

import (
	"strings"
	"testing"
	"time"
)

// TestProbeLedgerAggregates 一次探测一笔账：维度 (kind, lane) 聚合 attempt/failure/latency。
func TestProbeLedgerAggregates(t *testing.T) {
	l := NewProbeLedger()
	l.Record("checkin", "cn", 120*time.Millisecond, true, nil)
	l.Record("checkin", "cn", 80*time.Millisecond, false, nil)
	l.Record("keepalive", "global", 50*time.Millisecond, true, nil)

	rows := l.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows=%d want 2（同 kind+lane 应聚合；实际 %+v）", len(rows), rows)
	}
	// 排序：checkin < keepalive
	if rows[0].Kind != "checkin" || rows[0].Lane != "cn" {
		t.Fatalf("首行 = %+v want checkin/cn（快照须稳定排序）", rows[0])
	}
	st := rows[0].Stat
	if st.Attempts != 2 || st.Failures != 1 {
		t.Errorf("attempts/failures = %d/%d want 2/1", st.Attempts, st.Failures)
	}
	if st.SumLatencyMs != 200 {
		t.Errorf("sum_latency_ms = %d want 200", st.SumLatencyMs)
	}
	if got := st.MeanLatencyMs(); got != 100 {
		t.Errorf("mean latency = %v want 100", got)
	}
}

// TestProbeLedgerNilSafe nil 接收者与非 nil 但空标签都不 panic，且空标签有兜底键。
func TestProbeLedgerNilSafe(t *testing.T) {
	var l *ProbeLedger
	l.Record("x", "y", time.Second, true, nil) // 不得 panic
	if rows := l.Snapshot(); rows != nil {
		t.Errorf("nil 账本快照 = %+v want nil", rows)
	}

	l2 := NewProbeLedger()
	l2.Record("", "", 0, true, nil)
	rows := l2.Snapshot()
	if len(rows) != 1 || rows[0].Kind != "(none)" || rows[0].Lane != "(none)" {
		t.Errorf("空标签兜底 = %+v want (none)/(none)", rows)
	}
}

// TestProbeLedgerCreditsUnknownIsNotZero 成本未知时**不写 0**：
// 快照无样本、Prometheus 整块省略 credits 序列（0 会被 rate()/sum() 当真值）。
func TestProbeLedgerCreditsUnknownIsNotZero(t *testing.T) {
	l := NewProbeLedger()
	l.Record("blackcat", "cn", time.Second, true, nil)

	st := l.Snapshot()[0].Stat
	if st.CostKnown() {
		t.Errorf("nil credits 不该产生成本样本：%+v", st)
	}
	if st.CreditsSamples != 0 || st.CreditsSum != 0 {
		t.Errorf("credits 样本/合计 = %d/%d want 0/0（尚无观测）", st.CreditsSamples, st.CreditsSum)
	}

	p := NewPrometheus()
	p.ProbeLedger("yg_", l)
	text := p.String()
	if strings.Contains(text, "probe_credits_total") {
		t.Errorf("成本未知却暴露了 credits 序列（等于写 0）：\n%s", text)
	}
	if !strings.Contains(text, `probe_attempts_total{kind="blackcat",lane="cn"} 1`) {
		t.Errorf("缺少 attempts 序列：\n%s", text)
	}
}

// TestProbeLedgerCreditsKnownExposed 一旦真的量到成本（样本 > 0），才输出 credits 序列。
func TestProbeLedgerCreditsKnownExposed(t *testing.T) {
	l := NewProbeLedger()
	d := int64(7)
	l.Record("blackcat", "cn", time.Second, true, &d)

	p := NewPrometheus()
	p.ProbeLedger("yg_", l)
	text := p.String()
	if !strings.Contains(text, `probe_credits_total{kind="blackcat",lane="cn"} 7`) {
		t.Errorf("有样本却未暴露 credits：\n%s", text)
	}
}

// TestProbeLedgerBounded 维度上限：超限丢弃新维度，已有维度继续计数（内存不无界增长）。
func TestProbeLedgerBounded(t *testing.T) {
	l := NewProbeLedger()
	for i := 0; i < l.maxKeys+10; i++ {
		l.Record("kind-"+itoa(i), "cn", time.Millisecond, true, nil)
	}
	if got := len(l.Snapshot()); got != l.maxKeys {
		t.Errorf("维度数 = %d want 上限 %d", got, l.maxKeys)
	}
	// 上限内已有维度仍可累加
	l.Record("kind-0", "cn", time.Millisecond, true, nil)
	if rows := l.Snapshot(); rows[0].Stat.Attempts != 2 {
		t.Errorf("已达上限后既有维度应继续计数，实际 attempts=%d", rows[0].Stat.Attempts)
	}
}
