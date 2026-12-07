// trigger_sibling_test.go 同族事件聚合：一次上游故障影响多个模型时，
// 一轮诊断要能看到「还有谁一起挂了」，而不是每个模型各起一轮各说一遍。
package opsagent

import (
	"strings"
	"testing"
	"time"
)

// mkTrigger 走与生产一致的 Normalize 生成唯一 ID。
func mkTrigger(kind TriggerKind, scope string, at time.Time) Trigger {
	tr := Trigger{Kind: kind, Scope: scope, At: at}
	tr.Normalize(at)
	return tr
}

// TestNormalizeIDIncludesScope 同秒不同模型必须得到不同 ID（修复误丢）。
func TestNormalizeIDIncludesScope(t *testing.T) {
	now := time.Now()
	a := mkTrigger(TriggerModelBlocked, "model-a", now)
	b := mkTrigger(TriggerModelBlocked, "model-b", now)
	if a.ID == b.ID {
		t.Fatalf("同秒不同模型 ID 不应相同：%s", a.ID)
	}
	if !strings.Contains(a.ID, "model-a") {
		t.Fatalf("ID 应含 scope：%s", a.ID)
	}
}

// TestSiblingsCollectsOtherScopes 窗口内其他 Scope 应被收集，本 Scope 排除。
func TestSiblingsCollectsOtherScopes(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	for _, m := range []string{"model-a", "model-b", "model-c"} {
		if _, ok := s.accept(mkTrigger(TriggerModelBlocked, m, now), now); !ok {
			t.Fatalf("%s 应被接受", m)
		}
	}
	got := s.siblings(TriggerModelBlocked, "model-a", 5*time.Minute, now, 8)
	if len(got) != 2 || got[0] != "model-b" || got[1] != "model-c" {
		t.Fatalf("siblings=%v，期望 [model-b model-c]", got)
	}
}

// TestSiblingsIgnoresStale 窗口外的事件不收集。
func TestSiblingsIgnoresStale(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	old := now.Add(-10 * time.Minute)
	s.accept(mkTrigger(TriggerModelBlocked, "old-model", old), old)
	s.accept(mkTrigger(TriggerModelBlocked, "cur", now), now)
	if got := s.siblings(TriggerModelBlocked, "cur", 5*time.Minute, now, 8); len(got) != 0 {
		t.Fatalf("过期事件不应被收集：%v", got)
	}
}

// TestSiblingsSeesDebouncedEvents 被去抖丢弃的事件也要能被同族看到。
func TestSiblingsSeesDebouncedEvents(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	s.accept(mkTrigger(TriggerModelBlocked, "flaky", now), now)
	s.accept(mkTrigger(TriggerModelBlocked, "flaky", now.Add(time.Second)), now.Add(time.Second))
	s.accept(mkTrigger(TriggerModelBlocked, "other", now.Add(2*time.Second)), now.Add(2*time.Second))
	got := s.siblings(TriggerModelBlocked, "other", 5*time.Minute, now.Add(2*time.Second), 8)
	if len(got) != 1 || got[0] != "flaky" {
		t.Fatalf("被去抖的模型也应被收集，got=%v", got)
	}
}

// TestSiblingsRespectsLimit 结果数受 limit 限制。
func TestSiblingsRespectsLimit(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	for _, m := range []string{"a", "b", "c", "d", "e"} {
		s.accept(mkTrigger(TriggerModelBlocked, m, now), now)
	}
	if got := s.siblings(TriggerModelBlocked, "z", 5*time.Minute, now, 3); len(got) != 3 {
		t.Fatalf("limit=3 应截断为 3，got=%d", len(got))
	}
}

// TestSiblingsIgnoresOtherKinds 不同 Kind 不混入。
func TestSiblingsIgnoresOtherKinds(t *testing.T) {
	s := newTriggerState()
	now := time.Now()
	s.accept(mkTrigger(TriggerCreditLow, "credit-x", now), now)
	s.accept(mkTrigger(TriggerModelBlocked, "m1", now), now)
	if got := s.siblings(TriggerModelBlocked, "m2", 5*time.Minute, now, 8); len(got) != 1 || got[0] != "m1" {
		t.Fatalf("不应混入其他 Kind，got=%v", got)
	}
}
