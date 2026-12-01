// tools.go 工具调用计数（P1-1，2026-11-30）。
//
// 为什么单独一个账本：agent 的一次任务会打几十次工具，但 /metrics 此前只能看到
// 「请求失败率」——某个工具一直失败时，曲线是平的。这里只数**名字**，不数参数、
// 不数耗时（参数与耗时属 v2，需要每帧时间戳，会把流式热路径变重）。
//
// 口径：
//   - 名字来自网关**已经解析出的** tool_calls（流式 delta / 非流式 message），
//     不二次解析响应体语义；
//   - 解析不到名字 → "unknown"，不猜（与四态纪律一致）；
//   - 维度上限 64：工具名来自客户端/模型，属可伪造标签。
package metrics

import (
	"sort"
	"sync"
)

// toolMaxDims 工具名维度上限（防伪造标签打爆内存）。
const toolMaxDims = 64

// ToolUnknown 解析不到工具名时的桶名。
const ToolUnknown = "unknown"

// ToolLedger 并发安全的工具调用计数。
type ToolLedger struct {
	mu sync.Mutex
	by map[string]int64
}

// NewToolLedger 构造账本。
func NewToolLedger() *ToolLedger {
	return &ToolLedger{by: map[string]int64{}}
}

// Record 记一次工具调用。空名落 unknown。
func (l *ToolLedger) Record(name string) {
	if l == nil {
		return
	}
	if name == "" {
		name = ToolUnknown
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.by[name]; !ok && len(l.by) >= toolMaxDims-1 {
		name = ToolUnknown
	}
	l.by[name]++
}

// ToolRow Snapshot 的一行（按名字排序，输出稳定）。
type ToolRow struct {
	Tool  string `json:"tool"`
	Count int64  `json:"count"`
}

// Snapshot 返回按名字排序的计数副本。
func (l *ToolLedger) Snapshot() []ToolRow {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	rows := make([]ToolRow, 0, len(l.by))
	for n, c := range l.by {
		rows = append(rows, ToolRow{Tool: n, Count: c})
	}
	l.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].Tool < rows[j].Tool })
	return rows
}

// ToolCalls 把账本写成 Prometheus 文本；nil 或空账本时整块不出现。
func (p *Prometheus) ToolCalls(prefix string, l *ToolLedger) {
	if p == nil || l == nil {
		return
	}
	rows := l.Snapshot()
	if len(rows) == 0 {
		return
	}
	p.Help(prefix+"tool_calls_total", "Tool calls emitted by upstream, by tool name.").
		Type(prefix+"tool_calls_total", "counter")
	for _, r := range rows {
		p.Counter(prefix+"tool_calls_total", r.Count, `tool="`+probeEscape(r.Tool)+`"`)
	}
}
