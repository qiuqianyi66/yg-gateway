// autoroute.go 确定性 auto 路由。
//
// 背景（2026-12-02）：客户端显式请求 model=auto 时，按请求形态选一个真实模型。
// 为什么是规则而不是学习型路由：arXiv 2608.14641（四路由器 × 四 benchmark ×
// 290 冻结任务）实测，三个路由器输出近恒定档位，固定中档在三个 benchmark 上
// 与最好的路由器打平，检测不到任务级显著优势——收益来自选对档位，不是逐请求猜难度。
//
// 档位依据：docs/research/m1/m1-round18-model-matrix-2026-12-02.md（17 模型 × 10 任务）。
// 只影响显式请求 auto 的请求；指定了模型名的请求一个字都不改（透明代理底线）。
package server

import (
	"net/http"

	"yg-gateway/internal/session"
)

// AutoModel 是 auto 路由的哨兵裸名（客户端写 "cn:auto" 或 "auto"）。
const AutoModel = "auto"

// autoLongContextBytes 是唯一会触发升档的阈值：messages 原始字节 > 3 MiB。
//
// 这个数不是拍的，是从 DSH 真机流量反推的（reqlog 2026-11-30 + 12-01，937 条）：
//
//	est_prompt_tokens  P50 = 431,951   P90 = 517,482   P99 = 548,165
//
// 按混合中英文 2.5 字节/token 折算，P99 ≈ 1.4 MiB。取 3 MiB = P99 之上留一倍余量，
// 只有真正异常的请求（历史失控膨胀）才升档。
//
// 为什么不用 120 KiB：那是早期拍的值（≈4 万 token），远低于 DSH 的 P50，
// 会让 100% 的 DSH 请求命中本规则、全部切到 glm-5.3——成本 ×6.3 而收益为零
// （矩阵里 deepseek-v4.1-flash 与实际在跑的 84% 成功率都说明它扛得住）。
const autoLongContextBytes = 3 * 1024 * 1024

// pickAutoModel 按确定性规则选模型。
//
// 规则只有一条：极端长上下文 → glm-5.3，其余一律 deepseek-v4.1-flash。
//
// 为什么曾经的工具密集型 / 代码块两条规则被删掉（2026-12-02，基于真机数据修正）：
//   - 矩阵里 deepseek-v4.1-flash 10/10 满分（含 T6 写可 apply 的 diff），
//     glm-5.3 同样 10/10 但成本 0.69 vs 0.11（×6.3）——同样满分没有升级理由；
//   - DSH 是 coding agent，必然声明 3+ tools 且必然带代码块，那两条规则会让它
//     100% 走 glm-5.3，等于把最贵的档位设成默认；
//   - 真机 937 条里 DSH 一直用 flash，成功率 84.4%，没有证据表明它需要升级。
//
// 参数只用 view：工具数量曾经是决策项，但真机数据否定了那条规则（见上），
// 现在不再需要 declaredTools，调用方也就不必传。
func pickAutoModel(view *session.RequestView) string {
	if contextBytes(view) > autoLongContextBytes {
		return "glm-5.3"
	}
	return "deepseek-v4.1-flash"
}

// contextBytes 估算请求上下文体积（system + messages + tools 三段原始字节）。
//
// 只算 messages 会系统性低估：DSH 一类 coding agent 的 tools 定义本身可达几十 KB，
// system 也有数 KB。护栏估算（guardrail.go 的 applyGuardrail）同样取这三段，
// 两处同源才能让阈值与 est_prompt_tokens 的实测分位真正对齐。
//
// 用原始 JSON 字节而非 token：只需要跨阈值判断，字节是零成本的代理量。
func contextBytes(view *session.RequestView) int {
	return len(view.Raw("system")) + len(view.Raw("messages")) + len(view.Raw("tools"))
}

// resolveAutoModel 处理 model=auto 的完整决策链：规则选档 → 分类器微调
// （classifier.go，蒸馏自 magpie）→ 写解读头。返回真实模型名与是否命中。
//
// 分类器只在注入 SelfCall 时启用；失败降级（Source=fallback），不阻塞路由。
// 难度 4 与长上下文规则同向：都升到 glm-5.3，不出现两条规则互相打架。
func (h *Handler) resolveAutoModel(w http.ResponseWriter, view *session.RequestView, realm string, p *chatPrep) (string, bool) {
	picked := pickAutoModel(view)
	if picked == "" {
		return "", false
	}
	if h.cfg.SelfCall != nil && p.interp != nil {
		if msg := lastUserMessage(view); msg != "" {
			// 非阻塞分类：缓存命中立即用，否则后台算（pending），下一次同消息生效。
			cls := h.classifyQuick(msg)
			p.interp.Intent = cls.Intent
			p.interp.Difficulty = cls.Difficulty
			p.interp.ClassifySource = cls.Source
			if cls.Difficulty >= 4 && picked == "deepseek-v4.1-flash" {
				picked = "glm-5.3"
			}
			// 头部要与实际一致：interpret() 的规则推荐可能已被分类器升档覆盖。
			p.interp.Recommended = picked
			setInterpretHeaders(w, p.interp)
		}
	}
	// 日志/用量按真实模型记：否则 reqlog 里只有 auto，成本无法归因。
	if p.modelStr != "" {
		p.modelStr = realm + ":" + picked
	}
	return picked, true
}
