// capability.go 能力预检（P1-2，2026-11-30）。
//
// 为什么需要：agent 客户端会把 tools[] 无条件发给任何模型。模型显式不支持工具调用时，
// 上游要么静默忽略 tools（客户端等一个永远不会来的 tool_call，跑到超时），要么报一个
// 与本意无关的错。网关在**已知**的情况下就地 400，客户端能立刻换模型。
//
// 三值纪律（AGENTS.md「缺失≠否定」）：
//   - 目录显式 supports_tool_call=false → 400 capability_mismatch；
//   - 字段缺失（nil）        → unknown，放行；
//   - 模型不在目录 / 目录未拉到 → unknown，放行（冷启动不得把真实模型 400 掉）。
//
// 数据源刻意只用 modelsCache 的**已有快照**（TTL 10min，由 /v1/models 或后台刷新填充）：
// 预检在请求热路径上，不能为了判能力再打一轮上游探测；快照空 = unknown = 放行。
package server

import "net/http"

// capabilityMismatch 报告「请求带了 tools[]，且目录**显式**声明该模型不支持工具调用」。
func (h *Handler) capabilityMismatch(bareModel string, hasTools bool) bool {
	if !hasTools || bareModel == "" {
		return false
	}
	snap := h.modelsCache.snapshot()
	if len(snap) == 0 {
		return false
	}
	for _, m := range snap {
		_, bare := resolveModel(m.ID)
		if bare != bareModel {
			continue
		}
		return m.SupportsToolCall != nil && !*m.SupportsToolCall
	}
	return false // 不在目录：unknown，放行
}

// writeCapabilityMismatch 400 + capability_mismatch（与 invalid_request 区分：
// 请求格式合法，是模型能力不匹配；客户端可据此换模型而不是改参数）。
func writeCapabilityMismatch(w http.ResponseWriter, hardModel string) {
	writeOpenAIError(w, http.StatusBadRequest, "capability_mismatch",
		"model "+hardModel+" does not support tool calls; remove tools[] or pick a tool-capable model")
}
