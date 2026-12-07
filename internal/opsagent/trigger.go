// trigger.go 事件源（super-agent 引进 Stage 1）。
//
// 为什么需要（2026-12-02）：现有 Runtime.Run 只有 600 秒定时巡检，故障发生
// 后要等下一轮才被看见；而 402 / 11102 / 全池不可用本来就在 chatflow 里被
// 识别成错误码，是天然事件，只是没人听。本文件把「事件 → 一轮诊断」打通。
//
// 三条硬约束（来自 docs/research/super-agent-adoption-plan.md）：
//  1. 非阻塞：chatflow 是热路径，塞不进 channel 就丢，绝不等待；
//  2. 去抖：同 Kind 在 triggerDebounce 内只触发一次，否则 402 风暴会连起十轮；
//  3. 幂等：同 ID 不重跑。
//
// 默认关闭：Inject 在 triggers 为 nil 时直接返回 false，行为与现状完全一致。
package opsagent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// TriggerKind 事件类型。
type TriggerKind string

const (
	TriggerSchedule     TriggerKind = "schedule"
	TriggerModelBlocked TriggerKind = "model_blocked"
	TriggerCreditLow    TriggerKind = "credit_low"
	TriggerManual       TriggerKind = "manual"
)

// triggerDebounce 同一去抖作用域的最小触发间隔。
// 取值依据：402/11102 风暴通常持续数十秒，5 分钟足够覆盖一轮诊断且不会
// 因为重试而反复起 turn。
const triggerDebounce = 5 * time.Minute

// triggerDebounceMax 持续故障时的去抖上限（指数放大封顶）。
// 同一模型持续 11102 每小时最多起一轮，避免免费额度也被刷爆。
const triggerDebounceMax = 60 * time.Minute

// triggerQueueSize 事件队列容量。满即丢（热路径不等待）。
const triggerQueueSize = 8

// triggerUrgentQueueSize 人工触发的独立队列容量（不参与故障风暴的丢弃）。
const triggerUrgentQueueSize = 4

// Trigger 一次不可变事件。
type Trigger struct {
	ID   string      `json:"id"`
	Kind TriggerKind `json:"kind"`
	// Scope 去抖作用域（2026-12-03）：同一 Kind 下按对象分开去抖，如模型名。
	// 空 = 只按 Kind（向后兼容）。修复「模型 A 触发后，5 分钟内模型 B 的故障
	// 被 lastByKind 静默吞掉」。
	Scope   string          `json:"scope,omitempty"`
	At      time.Time       `json:"at"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// debounceKey 去抖键：Kind|Scope；Scope 空时退化为 Kind。
func (t Trigger) debounceKey() string {
	if t.Scope == "" {
		return string(t.Kind)
	}
	return string(t.Kind) + "|" + t.Scope
}

// Normalize 补齐 ID 与时间；ID 形如 kind|scope@RFC3339。
//
// ID 必须带 Scope（2026-12-03 第 6 轮修复）：原来只带 Kind，同一秒内
// 模型 A 与模型 B 的事件 ID 相同 → 第二个被 seen 幂等逻辑误判成重复丢掉。
func (t *Trigger) Normalize(now time.Time) {
	if t.At.IsZero() {
		t.At = now
	}
	if t.ID == "" {
		t.ID = fmt.Sprintf("%s@%s", t.debounceKey(), t.At.UTC().Format("20060102T150405"))
	}
}

// Prompt 把事件转成给模型的用户消息。未知 Kind 走通用诊断提示（不丢事件）。
func (t Trigger) Prompt() string {
	switch t.Kind {
	case TriggerSchedule:
		return defaultRuntimePrompt
	case TriggerModelBlocked:
		subject := "上游模型不可用"
		if t.Scope != "" {
			subject = "模型 " + t.Scope + " 不可用"
		}
		return "检测到" + subject + "事件（model_blocked），请先调用 gateway_status 与 recent_errors，" +
			"判断是暂时限流（6004）还是该账号无此模型（11102），再给出只读结论。事件载荷：" + string(t.Payload)
	case TriggerCreditLow:
		return "检测到积分/配额告警，请调用 gateway_status 与 request_stats 核对积分构成，" +
			"给出是否接近 credit_floor 的只读结论。事件载荷：" + string(t.Payload)
	case TriggerManual:
		if len(t.Payload) > 0 {
			var s string
			if json.Unmarshal(t.Payload, &s) == nil && strings.TrimSpace(s) != "" {
				return s
			}
		}
		return "人工触发一轮巡检。"
	default:
		return "收到未知类型事件 " + string(t.Kind) + "，请做一轮通用只读巡检。事件载荷：" + string(t.Payload)
	}
}

// baseWindowFor 按事件类型给基础去抖窗口（2026-12-03 迭代）。
//
// 统一 5 分钟是错的：人工触发点按钮想立刻诊断，被 5 分钟去抖挡住不可接受；
// 积分变化以小时计，5 分钟窗口会让同一件事反复起 turn。
func baseWindowFor(kind TriggerKind) time.Duration {
	switch kind {
	case TriggerManual:
		return 30 * time.Second // 人工触发：只防连点
	case TriggerCreditLow:
		return 30 * time.Minute // 积分变化慢
	default:
		return triggerDebounce // 5 分钟
	}
}

// maxWindowFor 去抖窗口的指数放大上限；人工触发不放大（每次都是显式操作）。
func maxWindowFor(kind TriggerKind) time.Duration {
	if kind == TriggerManual {
		return baseWindowFor(kind)
	}
	return triggerDebounceMax
}

// triggerState 事件队列与去抖状态。
type triggerState struct {
	mu    sync.Mutex
	queue chan Trigger
	// urgentQueue 人工触发专用：故障风暴占满主队列时仍能落地。
	urgentQueue chan Trigger
	seen        map[string]time.Time // ID -> 首次接收时间
	// lastByKey / strikeByKey 按去抖键（Kind|Scope）记录：
	// last=上次真正触发时间，strike=连续触发次数（用于窗口指数放大）。
	lastByKey   map[string]time.Time
	strikeByKey map[string]int
	// lastSeenByKey 每个去抖键最近一次「收到事件」的时间（含被去抖丢弃的）。
	// 与 lastByKey 的区别：lastByKey 只在真正触发时更新，这个每次收到都更新。
	// 用途：上游一次故障会让多个模型同时报 11102，这一轮诊断需要知道
	// 「同一时段还有哪些模型也挂了」，而不是每个模型各起一轮各自说一遍。
	lastSeenByKey map[string]time.Time
	// pendingCount 窗口内被去抖丢掉的事件次数；下次真正触发时注入 Payload，
	// 让模型能区分「偶发一次」和「15 分钟内被挡 8 次」。
	pendingCount map[string]int
}

func newTriggerState() *triggerState {
	return &triggerState{
		queue:         make(chan Trigger, triggerQueueSize),
		urgentQueue:   make(chan Trigger, triggerUrgentQueueSize),
		seen:          make(map[string]time.Time),
		lastByKey:     make(map[string]time.Time),
		strikeByKey:   make(map[string]int),
		pendingCount:  make(map[string]int),
		lastSeenByKey: make(map[string]time.Time),
	}
}

// siblings 返回 within 内同 Kind、非本 Scope 的其他事件源（排序去重，最多 limit 个）。
// 用途：一次上游故障会让多个模型同时报 11102；让这一轮诊断看到「还有谁一起挂了」，
// 而不是每个模型各起一轮、各自重复同一个结论。
func (s *triggerState) siblings(kind TriggerKind, scope string, within time.Duration, now time.Time, limit int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := string(kind) + "|"
	cut := now.Add(-within)
	seen := make(map[string]struct{}, len(s.lastSeenByKey))
	var out []string
	for k, at := range s.lastSeenByKey {
		if !strings.HasPrefix(k, prefix) || at.Before(cut) {
			continue
		}
		other := strings.TrimPrefix(k, prefix)
		if other == "" || other == scope {
			continue
		}
		if _, dup := seen[other]; dup {
			continue
		}
		seen[other] = struct{}{}
		out = append(out, other)
	}
	sort.Strings(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// windowFor 当前去抖窗口：第 n 次连续触发为 base * 2^(n-1)，封顶 maxWindowFor。
// 设计意图：偶发故障 base 就够；持续故障按指数放大，最多每小时一轮，
// 避免诊断本身变成负担。
func (s *triggerState) windowFor(t Trigger, key string) time.Duration {
	base := baseWindowFor(t.Kind)
	max := maxWindowFor(t.Kind)
	n := s.strikeByKey[key]
	if n <= 1 {
		return base
	}
	w := base
	for i := 1; i < n; i++ {
		w *= 2
		if w >= max {
			return max
		}
	}
	return w
}

// mergeTriggerCount 把窗口内被去抖丢掉的次数写进 Payload。
// 对象就地加 merged_dropped；非对象包一层，不丢原始内容。
func mergeTriggerCount(raw json.RawMessage, n int) json.RawMessage {
	if n <= 0 {
		return raw
	}
	if len(raw) == 0 {
		return json.RawMessage(fmt.Sprintf(`{"merged_dropped":%d}`, n))
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return json.RawMessage(fmt.Sprintf(`{"merged_dropped":%d,"raw":%s}`, n, string(raw)))
	}
	m["merged_dropped"] = n
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// accept 去抖 + 幂等 + 合并计数；返回（可能被注入合并计数的）事件与是否接受。
func (s *triggerState) accept(t Trigger, now time.Time) (Trigger, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.seen[t.ID]; dup {
		return t, false
	}
	// 先记「收到过」再判断去抖：被丢弃的事件同样要能被同族诊断看到。
	if t.Scope != "" {
		s.lastSeenByKey[t.debounceKey()] = now
	}
	key := t.debounceKey()
	if last, ok := s.lastByKey[key]; ok {
		w := s.windowFor(t, key)
		gap := now.Sub(last)
		if gap < w {
			s.pendingCount[key]++
			return t, false
		}
		// 间隔超过两倍窗口：视为问题已恢复，重新计数。
		if gap > 2*w {
			s.strikeByKey[key] = 0
		}
	}
	if n := s.pendingCount[key]; n > 0 {
		delete(s.pendingCount, key)
		t.Payload = mergeTriggerCount(t.Payload, n)
	}
	s.seen[t.ID] = now
	s.lastByKey[key] = now
	s.strikeByKey[key]++
	// 清理过老 ID 与去抖状态，避免无界增长；保留两倍最大窗口足够幂等。
	if len(s.seen) > 256 {
		cut := now.Add(-2 * triggerDebounceMax)
		for id, at := range s.seen {
			if at.Before(cut) {
				delete(s.seen, id)
			}
		}
		for k, at := range s.lastByKey {
			if at.Before(cut) {
				delete(s.lastByKey, k)
				delete(s.strikeByKey, k)
				delete(s.pendingCount, k)
			}
		}
		for k, at := range s.lastSeenByKey {
			if at.Before(cut) {
				delete(s.lastSeenByKey, k)
			}
		}
	}
	return t, true
}

// Inject 非阻塞投递一个事件；返回 false 表示被丢弃（队列满/去抖/重复）。
// 这是 chatflow 热路径唯一该调的方法：绝不阻塞、绝不返回错误。
//
// manual 走独立小队列（2026-12-03 迭代）：故障风暴把主队列占满时，
// 人工点击「立刻诊断」仍必须能落地，不能被模型事件挤掉。
func (r *Runtime) Inject(t Trigger) bool {
	if r == nil || r.triggers == nil {
		return false
	}
	t.Normalize(time.Now())
	t, ok := r.triggers.accept(t, t.At)
	if !ok {
		return false
	}
	if t.Kind == TriggerManual {
		select {
		case r.triggers.urgentQueue <- t:
			return true
		default:
			logRuntime("丢弃事件：人工队列已满 id=%s", t.ID)
			return false
		}
	}
	select {
	case r.triggers.queue <- t:
		return true
	default:
		logRuntime("丢弃事件：队列已满 kind=%s id=%s", t.Kind, t.ID)
		return false
	}
}
