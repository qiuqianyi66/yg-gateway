// trigger_debounce_test.go 去抖按 Scope 分开 + 持续故障指数放大 + 按 Kind 取窗口。
package opsagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func mustAccept(t *testing.T, s *triggerState, tr Trigger, now time.Time) Trigger {
	t.Helper()
	got, ok := s.accept(tr, now)
	if !ok {
		t.Fatalf("事件 %s 应被接受", tr.ID)
	}
	return got
}

func mustReject(t *testing.T, s *triggerState, tr Trigger, now time.Time) {
	t.Helper()
	if _, ok := s.accept(tr, now); ok {
		t.Fatalf("事件 %s 应被拒绝", tr.ID)
	}
}

// TestDebouncePerScope 钉住 2026-12-03 的修复：不同模型各自去抖，互不吞并。
func TestDebouncePerScope(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	mustAccept(t, s, Trigger{ID: "a1", Kind: TriggerModelBlocked, Scope: "model-a", At: now}, now)
	mustAccept(t, s, Trigger{ID: "b1", Kind: TriggerModelBlocked, Scope: "model-b", At: now}, now)
	mustReject(t, s, Trigger{ID: "a2", Kind: TriggerModelBlocked, Scope: "model-a", At: now.Add(time.Minute)}, now.Add(time.Minute))
}

// TestDebounceExponentialBackoff 同 Scope 连续触发时窗口按 2 倍放大。
func TestDebounceExponentialBackoff(t *testing.T) {
	s := newTriggerState()
	base := time.Now()
	mustAccept(t, s, Trigger{ID: "x1", Kind: TriggerModelBlocked, Scope: "m", At: base}, base)
	t2 := base.Add(5 * time.Minute)
	mustAccept(t, s, Trigger{ID: "x2", Kind: TriggerModelBlocked, Scope: "m", At: t2}, t2)
	// 第 2 次后窗口应放大到 10 分钟。
	t3 := t2.Add(6 * time.Minute)
	mustReject(t, s, Trigger{ID: "x3", Kind: TriggerModelBlocked, Scope: "m", At: t3}, t3)
	t4 := t2.Add(10 * time.Minute)
	mustAccept(t, s, Trigger{ID: "x4", Kind: TriggerModelBlocked, Scope: "m", At: t4}, t4)
}

// TestDebounceResetAfterLongGap 间隔超过两倍窗口视为恢复，计数归零。
func TestDebounceResetAfterLongGap(t *testing.T) {
	s := newTriggerState()
	base := time.Now()
	mustAccept(t, s, Trigger{ID: "r1", Kind: TriggerModelBlocked, Scope: "m", At: base}, base)
	t2 := base.Add(5 * time.Minute)
	mustAccept(t, s, Trigger{ID: "r2", Kind: TriggerModelBlocked, Scope: "m", At: t2}, t2)

	t3 := t2.Add(25 * time.Minute) // > 2*10min
	mustAccept(t, s, Trigger{ID: "r3", Kind: TriggerModelBlocked, Scope: "m", At: t3}, t3)
	s.mu.Lock()
	got := s.strikeByKey["model_blocked|m"]
	s.mu.Unlock()
	if got != 1 {
		t.Fatalf("strike 应重置为 1，实际 %d", got)
	}
}

// TestDebounceKeyFormat Scope 空时退化为 Kind，非空时拼接。
func TestDebounceKeyFormat(t *testing.T) {
	if got := (Trigger{Kind: TriggerManual}).debounceKey(); got != "manual" {
		t.Fatalf("空 Scope key=%q want manual", got)
	}
	if got := (Trigger{Kind: TriggerModelBlocked, Scope: "glm-5.3"}).debounceKey(); got != "model_blocked|glm-5.3" {
		t.Fatalf("key=%q want model_blocked|glm-5.3", got)
	}
}

// TestDebounceCapAtMax 连续触发多次后窗口封顶 60 分钟。
func TestDebounceCapAtMax(t *testing.T) {
	s := newTriggerState()
	s.mu.Lock()
	s.strikeByKey["model_blocked|m"] = 20 // 2^19 * 5min 远超上限
	w := s.windowFor(Trigger{Kind: TriggerModelBlocked}, "model_blocked|m")
	s.mu.Unlock()
	if w != triggerDebounceMax {
		t.Fatalf("窗口应封顶 %s，实际 %s", triggerDebounceMax, w)
	}
}

// TestWindowPerKind 人工触发 30 秒、积分 30 分钟、模型 5 分钟；人工不放大。
func TestWindowPerKind(t *testing.T) {
	s := newTriggerState()
	if w := s.windowFor(Trigger{Kind: TriggerManual}, "manual"); w != 30*time.Second {
		t.Fatalf("manual 窗口=%s want 30s", w)
	}
	if w := s.windowFor(Trigger{Kind: TriggerCreditLow}, "credit_low"); w != 30*time.Minute {
		t.Fatalf("credit_low 窗口=%s want 30m", w)
	}
	if w := s.windowFor(Trigger{Kind: TriggerModelBlocked}, "model_blocked|m"); w != 5*time.Minute {
		t.Fatalf("model_blocked 窗口=%s want 5m", w)
	}
	s.mu.Lock()
	s.strikeByKey["manual"] = 10
	w := s.windowFor(Trigger{Kind: TriggerManual}, "manual")
	s.mu.Unlock()
	if w != 30*time.Second {
		t.Fatalf("manual 不应放大，窗口=%s want 30s", w)
	}
}

// TestManualNotBlockedByModelEvents 人工触发不被模型事件的 5 分钟窗口挡住。
func TestManualNotBlockedByModelEvents(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	mustAccept(t, s, Trigger{ID: "m1", Kind: TriggerModelBlocked, Scope: "glm", At: now}, now)
	// 1 分钟后人工触发：不同 Kind，应立刻接受。
	manualAt := now.Add(time.Minute)
	mustAccept(t, s, Trigger{ID: "u1", Kind: TriggerManual, At: manualAt}, manualAt)
	// 20 秒后连点第二次：应被 30 秒去抖挡住。
	mustReject(t, s, Trigger{ID: "u2", Kind: TriggerManual, At: manualAt.Add(20 * time.Second)}, manualAt.Add(20*time.Second))
}

// TestPendingCountMergedIntoNextPayload 窗口内被丢弃的次数注入下次真正的触发。
func TestPendingCountMergedIntoNextPayload(t *testing.T) {
	s := newTriggerState()
	base := time.Now()
	mustAccept(t, s, Trigger{ID: "p1", Kind: TriggerModelBlocked, Scope: "m", At: base,
		Payload: json.RawMessage(`{"model":"m","count":1}`)}, base)
	// 窗口内再来 3 次，全部被去抖。
	for i := 2; i <= 4; i++ {
		at := base.Add(time.Duration(i) * 30 * time.Second)
		mustReject(t, s, Trigger{ID: "p" + string(rune('0'+i)), Kind: TriggerModelBlocked, Scope: "m", At: at}, at)
	}
	// 5 分钟后第 5 次：应带上 merged_dropped=3。
	t5 := base.Add(5 * time.Minute)
	got := mustAccept(t, s, Trigger{ID: "p5", Kind: TriggerModelBlocked, Scope: "m", At: t5,
		Payload: json.RawMessage(`{"model":"m","count":1}`)}, t5)
	if !strings.Contains(string(got.Payload), `"merged_dropped":3`) {
		t.Fatalf("Payload 应含 merged_dropped=3，实际 %s", got.Payload)
	}
	// 合并后计数清零：再丢弃一次不应继续累加旧值。
	s.mu.Lock()
	n := s.pendingCount["model_blocked|m"]
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("合并后 pendingCount 应清零，实际 %d", n)
	}
}
