// providerquota.go provider 免费额度的网关侧硬闸（F17）。
//
// FreeSpec 已经在 provider 包里描述了「额度是什么形状」，但没有任何消费方：
// 日请求/分钟请求超了仍然出站，只能等上游 429（额度窗、账号风险都更贵）。
// 本文件把 rpm / rpd 落成网关侧计数：超限立即 429、0 出站，错误语义归因
// `local_quota`（与上游真实 429 分开，排障时一眼能分清是谁拒的）。
//
// 边界：
//   - 只做**可数的** rpm / rpd；tpd（token 日限）需要逐请求 token 累计，
//     留给 usage 归因的下一刀（FreeSpec.DailyTokens 先只做数据）。
//   - 计数随进程重启清零；日切按本地时区 00:00（与 FreeSpec.ResetAt 的常见口径一致）。
package server

import (
	"sync"
	"time"
)

// ProviderFreeSpec 是 provider.FreeSpec 的运行期子集（server 不 import provider，
// 由装配层做一次转换，边界不新增依赖）。
type ProviderFreeSpec struct {
	RPM int // 0 = 未知/不限
	RPD int // 0 = 未知/不限
	TPD int // 0 = 未知/不限（当前不硬判）
	// RequiresCard 是否需要绑卡（只展示/准入提示，不参与出站）。
	RequiresCard bool
	Form         string // A/B/C/D（A=永久免费）；未知为空
	ResetKind    string
	ResetAt      string
}

// providerQuota 按 provider 维度记 rpm / rpd 计数。
type providerQuota struct {
	mu     sync.Mutex
	states map[string]*providerQuotaState
}

type providerQuotaState struct {
	day         string
	dayCount    int
	minute      int64
	minuteCount int
}

func newProviderQuota() *providerQuota {
	return &providerQuota{states: map[string]*providerQuotaState{}}
}

// check 判断此刻是否允许出站；允许时**同时计数**（一次出站算一次）。
// 返回 ok=false 时 reason 说明是哪条限额、retry 是建议等待时长（到日切/下一分钟）。
func (q *providerQuota) check(pid string, free *ProviderFreeSpec, now time.Time) (ok bool, reason string, retry time.Duration) {
	if q == nil || free == nil || (free.RPM <= 0 && free.RPD <= 0) {
		return true, "", 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.states == nil {
		q.states = map[string]*providerQuotaState{}
	}
	st := q.states[pid]
	if st == nil {
		st = &providerQuotaState{}
		q.states[pid] = st
	}
	day := now.Format("2006-01-02")
	if st.day != day {
		st.day = day
		st.dayCount = 0
	}
	minute := now.Unix() / 60
	if st.minute != minute {
		st.minute = minute
		st.minuteCount = 0
	}
	if free.RPD > 0 && st.dayCount >= free.RPD {
		return false, "daily_requests", untilNextDay(now)
	}
	if free.RPM > 0 && st.minuteCount >= free.RPM {
		return false, "rpm", untilNextMinute(now)
	}
	st.dayCount++
	st.minuteCount++
	return true, "", 0
}

// untilNextDay 到次日 00:00（本地时区）的剩余时长。
func untilNextDay(now time.Time) time.Duration {
	y, m, d := now.Date()
	next := time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
	return next.Sub(now)
}

// untilNextMinute 到下一分钟整点的剩余时长。
func untilNextMinute(now time.Time) time.Duration {
	return time.Duration(60-now.Unix()%60) * time.Second
}
