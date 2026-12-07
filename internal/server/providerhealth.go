// providerhealth.go provider / fallback 端点的健康状态机（F8，把 F15 的判定
// 窗口真正接进路由）。
//
// F15 只回答「这次失败该不该记到账号头上」，但窗口算出来之后没有消费方——
// 同一 provider 的下一个请求照样出站，继续撞同一堵墙、继续烧账号失败计数。
// 本文件补上消费方：按 **provider（或 fallback 端点）** 维度记连败与冷却窗，
// 冷却期内本地拒绝、0 出站；到期 half-open 只放 1 次试探，成功即复位。
//
// 与池级账号熔断（internal/pool）的分工：
//   - 账号熔断：某个账号（含它的 token）坏了 → 换号。
//   - provider 闸：某个出口坏了 / 额度窗未过 → 连换号都没用（同一 provider 下的
//     账号共享出口与 key 池），必须整条通道停一会儿。
//
// 状态只在进程内，重启清零（与 wafIP / idem 一致）：健康状态是"当下观测"，
// 不是需要跨重启继承的持久事实。
package server

import (
	"sync"
	"time"
)

const (
	// providerBreakerFails 连续多少次「上游抖 / 凭证失效」进冷却。
	providerBreakerFails = 3
	// providerBreakerCooldown 5xx 类故障的冷却时长。
	//
	// 取 5 分钟而不是 429 的 6h：5xx 是上游抖，恢复可能很快；定太长会惩罚刚恢复的
	// 通道，定太短会持续打一个正在挂的上游。429 的额度窗另算（见 providerFreeTierWindow）。
	providerBreakerCooldown = 5 * time.Minute
	// providerProbeLease half-open 试探的租约占位：试探请求迟迟没有回报（客户端取消、
	// 进程卡住）时，超过该时长自动允许下一次试探，避免闸门永久卡在"probe in flight"。
	providerProbeLease = 2 * providerCompatTimeout
)

// providerGate provider 级健康闸。零值不可用，用 newProviderGate 构造（测试可传零值
// 结构体后按需赋值；allow/note 内部对 nil states 做惰性初始化）。
type providerGate struct {
	mu     sync.Mutex
	states map[string]*providerGateState
}

type providerGateState struct {
	fails  int
	until  time.Time
	reason providerFailKind
	// probeAt 非零 = half-open 试探已放行、尚未回报；用于"只放 1 次"。
	probeAt time.Time
}

func newProviderGate() *providerGate {
	return &providerGate{states: map[string]*providerGateState{}}
}

func (g *providerGate) state(key string) *providerGateState {
	if g.states == nil {
		g.states = map[string]*providerGateState{}
	}
	st := g.states[key]
	if st == nil {
		st = &providerGateState{}
		g.states[key] = st
	}
	return st
}

// allow 判断此刻是否允许向该 key 出站。
//
// 返回 ok=false 时 wait 是剩余冷却时长，rate=true 表示这是额度窗（应回 429 语义）
// 而不是故障冷却（应回 503 语义）。
//
// half-open：冷却到期后只放 1 次试探（probeAt 占位）；试探期间其他请求继续本地拒绝。
func (g *providerGate) allow(key string, now time.Time) (ok bool, wait time.Duration, rate bool) {
	// nil 安全：测试与裸用场景常用 &Handler{...} 字面量构造（不经 NewHandler），
	// 此时 providerGate 为 nil。无闸 = 放行（与 F8 之前行为一致）。
	if g == nil {
		return true, 0, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.states[key]
	if st == nil {
		return true, 0, false
	}
	if now.Before(st.until) {
		return false, st.until.Sub(now), st.reason == pfRateLimit
	}
	if st.fails < providerBreakerFails {
		return true, 0, false // 正常；或额度窗已过（429 复位 fails=0）
	}
	// 熔断到期：half-open 单放
	if !st.probeAt.IsZero() && now.Sub(st.probeAt) < providerProbeLease {
		return false, 0, false // probe in flight：等它回报，别放大
	}
	st.probeAt = now
	return true, 0, false
}

// noteSuccess 一次成功出站：复位该 key 的全部健康状态。
func (g *providerGate) noteSuccess(key string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.states[key]
	if st == nil {
		return
	}
	st.fails = 0
	st.until = time.Time{}
	st.probeAt = time.Time{}
}

// noteFailure 记一次失败：按 F15 判定决定闸门动作。
//
//   - pfRateLimit：把窗口记成冷却（Retry-After 优先，否则 6h 默认），fails 清零；
//   - pfTransient / pfCredential：累计连败，达阈值进 5min 冷却；若这次是 half-open
//     试探失败，直接重新冷却（试探失败=上游仍坏，不给第二次机会）；
//   - pfModelGone / pfClient：provider 本身是活的（模型下线/请求问题），不动闸门。
func (g *providerGate) noteFailure(key string, pf *providerFailure, now time.Time) {
	if g == nil {
		return
	}
	if pf == nil {
		pf = &providerFailure{Kind: pfTransient, Reason: "provider failed"}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.state(key)
	switch pf.Kind {
	case pfRateLimit:
		w := pf.EffectiveWindow()
		if w <= 0 {
			w = providerFreeTierWindow
		}
		until := now.Add(w)
		if until.After(st.until) {
			st.until = until
		}
		st.reason = pfRateLimit
		st.fails = 0
		st.probeAt = time.Time{}
	case pfTransient, pfCredential:
		probing := !st.probeAt.IsZero()
		st.probeAt = time.Time{}
		if probing {
			st.fails = providerBreakerFails
		} else {
			st.fails++
		}
		if st.fails >= providerBreakerFails {
			st.until = now.Add(providerBreakerCooldown)
			st.reason = pf.Kind
		}
	default:
		// model_gone / client：不改变 provider 健康状态
	}
}
