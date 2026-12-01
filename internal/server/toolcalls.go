// toolcalls.go P1-1：非流式响应的工具调用计数。
//
// 流式走 upstream.WithToolCallObserver（在 name 被分片收敛删除之前回调），
// 这里补齐非流式：从聚合响应的 choices[].message.tool_calls[].function.name 取。
// 解析不到名字 → 记 unknown（不猜），与 metrics.ToolUnknown 一致。
package server

import "yg-gateway/internal/metrics"

// recordNonStreamToolCalls 把一次非流式响应里的工具调用记进账本（nil 时无操作）。
func recordNonStreamToolCalls(l *metrics.ToolLedger, resp map[string]any) {
	if l == nil || resp == nil {
		return
	}
	chs, _ := resp["choices"].([]any)
	for _, ci := range chs {
		c, _ := ci.(map[string]any)
		if c == nil {
			continue
		}
		msg, _ := c["message"].(map[string]any)
		if msg == nil {
			continue
		}
		tcs, _ := msg["tool_calls"].([]any)
		for _, tci := range tcs {
			tc, _ := tci.(map[string]any)
			if tc == nil {
				continue
			}
			fn, _ := tc["function"].(map[string]any)
			name, _ := fn["name"].(string)
			l.Record(name) // 空名由账本落 unknown
		}
	}
}
