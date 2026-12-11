// providerfail.go 非 codebuddy 上游失败的判定矩阵（F15）。
//
// 为什么单独成文件：codebuddy 的错误处置在 handler_errpolicy.go（按 Kind 罚账号），
// 但那条策略的隐含前提是「账号是稀缺资源，罚它能让坏号让位」。旁挂 provider 不成立——
// 一次 429 往往是**出口 IP 的免费额度窗**，不是账号坏了：罚账号会导致换 key 无效、
// 换号无效，还误伤健康号。404「Model is unavailable」同理：是模型下线，不是账号故障。
//
// 所以这里回答的只有一个问题：**这次失败该不该记到账号头上。**
//   - pfTransient  → 该（5xx/超时/断网，喂熔断计数）
//   - pfRateLimit  → 不该（额度窗，等窗口过去；默认 6h，Retry-After 优先）
//   - pfModelGone  → 不该（模型不可用，负缓存/摘模型）
//   - pfCredential → 该（401/403：凭证失效，冷却等重新授权）
//   - pfClient     → 不该（其余 4xx：请求的问题，换号也一样）
package server

import (
	"strings"
	"time"

	"yg-gateway/internal/logfmt"
)

type providerFailKind int

const (
	pfTransient providerFailKind = iota
	pfRateLimit
	pfModelGone
	pfCredential
	pfClient
	// pfLocalQuota 网关侧免费额度硬闸（F17）：rpm/rpd 超限，本地 429、0 出站。
	// 既不是账号的错，也不是上游的错——不罚账号、不冷却 provider。
	pfLocalQuota
)

func (k providerFailKind) String() string {
	switch k {
	case pfRateLimit:
		return "rate_limit"
	case pfModelGone:
		return "model_gone"
	case pfCredential:
		return "credential"
	case pfClient:
		return "client"
	case pfLocalQuota:
		return "local_quota"
	default:
		return "transient"
	}
}

// providerFreeTierWindow 是 429 未带 Retry-After 时的默认窗口。
//
// 取 6h 而不是 60s：免费额度按出口 IP 计，窗口通常到"上游的日切"或"几小时冷却"，
// 60s 后重试只会再撞一次墙并多烧一次失败计数。有 Retry-After 时一律以它为准。
const providerFreeTierWindow = 6 * time.Hour

// providerFailure 是一次 provider 失败的判定结果。
type providerFailure struct {
	Kind       providerFailKind
	Status     int
	RetryAfter time.Duration // Retry-After 解析值；0 = 上游未明示
	Reason     string
	Body       string // 截断后的响应体，仅用于日志
}

// EffectiveWindow 是"这盏灯要红多久"：限流窗优先，其余没有窗口。
func (f *providerFailure) EffectiveWindow() time.Duration {
	if f == nil || f.Kind != pfRateLimit {
		return 0
	}
	if f.RetryAfter > 0 {
		return f.RetryAfter
	}
	return providerFreeTierWindow
}

// penalizesAccount 报告这次失败该不该记到账号的失败计数上（喂熔断）。
func (f *providerFailure) penalizesAccount() bool {
	if f == nil {
		return true // 防御：判定缺失时保守按"上游故障"处理（与旧行为一致）
	}
	switch f.Kind {
	case pfRateLimit, pfModelGone, pfClient, pfLocalQuota:
		return false
	default:
		return true
	}
}

// classifyProviderFailure 把 (status, body, retryAfter) 映射成判定。
//
// 只看 status 与 body 里的明确文本，不做任何推断：body 里没有明确"模型不可用"
// 字样时，404 只按 model_gone 处理（404 在 provider 路径上没有别的合理解释）。
func classifyProviderFailure(status int, body string, retryAfter time.Duration) *providerFailure {
	f := &providerFailure{Status: status, RetryAfter: retryAfter, Body: logfmt.Truncate(body, 200)}
	lower := strings.ToLower(body)
	switch {
	case status == 429:
		f.Kind = pfRateLimit
		f.Reason = "429 rate limit"
	case status == 404 || strings.Contains(lower, "model is unavailable"):
		f.Kind = pfModelGone
		f.Reason = "model unavailable"
	case status == 401 || status == 403:
		f.Kind = pfCredential
		f.Reason = "credential rejected"
	case status >= 500:
		f.Kind = pfTransient
		f.Reason = "upstream 5xx"
	default:
		f.Kind = pfClient
		f.Reason = "client error"
	}
	return f
}

// noteProviderFailure 按判定决定是否把这次失败记到账号上，返回是否记了。
//
// 单一事实来源：轮转循环只调它，不自己判断 Kind——否则以后加一种"不罚"的形态
// 要改两处，漏一处就是"换个 key 也救不了"的线上事故。
func (h *Handler) noteProviderFailure(uid string, pf *providerFailure) bool {
	if pf == nil {
		pf = &providerFailure{Kind: pfTransient, Reason: "provider outbound failed"}
	}
	if pf.penalizesAccount() {
		h.cfg.Pool.NoteError(uid)
		return true
	}
	return false
}
