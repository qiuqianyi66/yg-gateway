// modeltier.go 同档位模型组与降级建议。
//
// 背景（2026-12-02）：11102「该后端无此模型」会让整条请求 400 失败，但池里同档位的
// 另一个模型往往完全可用。本文件只做**建议**，不改路由——把可选模型写进 gateway_hint，
// 由调用方决定是否换（改路由属于另一件事，需要单独评审）。
//
// 档位依据：2026-12-02 的 17 模型 × 10 任务矩阵实测（docs/research/m1/
// m1-round18-model-matrix-2026-12-02.md）。括号内为得分与 credits。
package server

import "strings"

// modelTiers 同档位模型组。组内按实测得分排序，第一个是首选。
//
// 为什么手写而不是从 /v1/models 动态推导：目录只给名字与倍率，不给「谁能在
// 11102 后接住谁」；档位是能力判断，必须来自评测，不能靠倍率猜。
var modelTiers = [][]string{
	// 强推理：复杂多步、长上下文（glm-5.3 10/10 @3.32，kimi-k3.1-pro 9/10 @5.85，
	// kimi-k3-1 8/10 @4.61）
	{"glm-5.3", "kimi-k3.1-pro", "kimi-k3-1"},
	// 代码/通用：满分且便宜（deepseek-v4.1-flash 10/10 @0.87，glm-5.4 8/10 @1.56）
	{"deepseek-v4.1-flash", "glm-5.4"},
	// 轻量：高频低价值（glm-5.3-flash 8/10 @0.16，hy4flash-free 8/10 @0）
	{"glm-5.3-flash", "hy4flash-free"},
	// 长文本：大 context 输出（glm-5.3 10/10，glm-5.2 8/10 @0.99）
	{"glm-5.3", "glm-5.2"},
}

// SuggestModelFallback 返回 blocked 模型同档位的候选（不含它自己，最多 2 个）。
//
// 入参接受带 "cn:" 前缀或裸名；返回值统一带前缀（与 /v1/models 输出一致，
// 调用方拿到即可直接发下一个请求）。未知模型返回 nil——不猜。
func SuggestModelFallback(blocked string) []string {
	bare := strings.TrimPrefix(strings.TrimSpace(blocked), "cn:")
	if bare == "" {
		return nil
	}
	for _, tier := range modelTiers {
		hit := false
		for _, m := range tier {
			if m == bare {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		out := make([]string, 0, 2)
		for _, m := range tier {
			if m == bare {
				continue
			}
			out = append(out, "cn:"+m)
			if len(out) == 2 {
				break
			}
		}
		return out
	}
	return nil
}
