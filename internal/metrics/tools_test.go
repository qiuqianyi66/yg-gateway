package metrics

import (
	"strings"
	"testing"
)

func TestToolLedgerAggregates(t *testing.T) {
	l := NewToolLedger()
	l.Record("read_file")
	l.Record("read_file")
	l.Record("grep")
	rows := l.Snapshot()
	if len(rows) != 2 || rows[0].Tool != "grep" || rows[0].Count != 1 || rows[1].Count != 2 {
		t.Fatalf("快照 = %+v want [grep:1 read_file:2]（按名排序）", rows)
	}
}

func TestToolLedgerEmptyNameIsUnknown(t *testing.T) {
	l := NewToolLedger()
	l.Record("")
	rows := l.Snapshot()
	if len(rows) != 1 || rows[0].Tool != ToolUnknown {
		t.Fatalf("空名应落 unknown，got %+v", rows)
	}
}

// 维度上限：超过上限的新名字全部并进 unknown，且 unknown 自身不无限膨胀。
func TestToolLedgerDimCap(t *testing.T) {
	l := NewToolLedger()
	for i := 0; i < toolMaxDims+20; i++ {
		l.Record(strings.Repeat("x", 3) + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	rows := l.Snapshot()
	if len(rows) > toolMaxDims {
		t.Fatalf("维度 = %d 超过上限 %d", len(rows), toolMaxDims)
	}
	var unknown int64
	for _, r := range rows {
		if r.Tool == ToolUnknown {
			unknown = r.Count
		}
	}
	if unknown == 0 {
		t.Fatalf("溢出名字必须落 unknown，快照 = %+v", rows)
	}
}

func TestToolLedgerNilSafe(t *testing.T) {
	var l *ToolLedger
	l.Record("x")
	if got := l.Snapshot(); got != nil {
		t.Fatalf("nil 账本快照应为 nil，got %+v", got)
	}
}

func TestToolCallsExposed(t *testing.T) {
	l := NewToolLedger()
	l.Record("read_file")
	var p Prometheus
	p.ToolCalls("yg_", l)
	out := p.String()
	if !strings.Contains(out, `yg_tool_calls_total{tool="read_file"} 1`) {
		t.Fatalf("暴露文本缺样本：\n%s", out)
	}
	// 反向断言：空账本整块不出现（不输出 help 壳子）。
	var p2 Prometheus
	p2.ToolCalls("yg_", NewToolLedger())
	if strings.Contains(p2.String(), "tool_calls_total") {
		t.Fatalf("空账本不应出现指标块：\n%s", p2.String())
	}
}
