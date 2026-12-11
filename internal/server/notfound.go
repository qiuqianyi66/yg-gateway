package server

import "net/http"

// notFound 未匹配路径 / 方法错误的 OpenAI 错误信封兜底。
//
// 405 的判定：Go 1.22 ServeMux 在「路径已注册但方法不符」时会把请求交给最长的
// 匹配模式，而 "/" 兜底模式对任意方法都匹配，所以这里无法从 mux 直接得知"是否
// 存在其他方法的同路径"。用已知路由表做显式判定：路径命中已知路由集合且方法与
// 该路径允许的方法不符 → 405；否则 404。显式表比探测 mux 内部状态更稳。
//
// 从 handler.go 拆出：新增 Gemini 路由后触发 check-depth 的 maxFileLines 棘轮
// （801 → 809）；拆函数比放宽阈值便宜，也不改变行为。
func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	known := map[string]map[string]bool{
		"/v1/chat/completions": {"POST": true},
		"/v1/messages":         {"POST": true},
		"/v1/models":           {"GET": true},
		"/v1beta/models":       {"GET": true},
		"/status":              {"GET": true},
		"/metrics":             {"GET": true},
		"/healthz":             {"GET": true},
	}
	if methods, ok := known[path]; ok {
		if !methods[r.Method] {
			w.Header().Set("Allow", allowHeader(methods))
			writeOpenAIError(w, http.StatusMethodNotAllowed, "method_not_allowed",
				"method "+r.Method+" not allowed on "+path)
			return
		}
	}
	writeOpenAIError(w, http.StatusNotFound, "not_found",
		"unknown endpoint: "+r.Method+" "+path)
}
