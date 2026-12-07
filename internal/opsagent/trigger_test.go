package opsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestInjectNilRuntimeIsFalse(t *testing.T) {
	var r *Runtime
	if r.Inject(Trigger{Kind: TriggerManual}) {
		t.Fatal("nil runtime 应返回 false")
	}
}

func TestInjectDedupAndDebounce(t *testing.T) {
	rt := newRuntimeForTest(t, &fakeRuntimeModel{}, nil, RuntimeConfig{Interval: time.Hour})
	now := time.Now()

	// 同 Kind 两次：第二次应被 5 分钟去抖拦下。
	a := Trigger{Kind: TriggerModelBlocked, At: now}
	b := Trigger{Kind: TriggerModelBlocked, At: now.Add(time.Second)}
	if !rt.Inject(a) {
		t.Fatal("首次事件应被接受")
	}
	if rt.Inject(b) {
		t.Fatal("同 Kind 1 秒后应被去抖拒绝")
	}

	// 不同 Kind 应接受。
	if !rt.Inject(Trigger{Kind: TriggerCreditLow, At: now}) {
		t.Fatal("不同 Kind 应被接受")
	}

	// 同 ID 重复应被幂等拒绝（即使 Kind 不同）。
	now2 := now.Add(triggerDebounce + time.Second)
	c := Trigger{ID: "fixed-id", Kind: TriggerManual, At: now2}
	if !rt.Inject(c) {
		t.Fatal("新 ID 应被接受")
	}
	d := Trigger{ID: "fixed-id", Kind: TriggerSchedule, At: now2}
	if rt.Inject(d) {
		t.Fatal("同 ID 重复应被幂等拒绝")
	}
}

func TestInjectQueueFullDrops(t *testing.T) {
	rt := newRuntimeForTest(t, &fakeRuntimeModel{}, nil, RuntimeConfig{Interval: time.Hour})
	// 直接填满内部队列，模拟消费者不在。
	for i := 0; i < triggerQueueSize; i++ {
		rt.triggers.queue <- Trigger{ID: fmt.Sprintf("fill-%d", i), Kind: TriggerKind(fmt.Sprintf("fillkind-%d", i))}
	}
	// 队列已满：Inject 应返回 false 而不是阻塞。
	done := make(chan bool, 1)
	go func() { done <- rt.Inject(Trigger{Kind: TriggerModelBlocked, At: time.Now()}) }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("队列满时 Inject 应返回 false")
		}
	case <-time.After(time.Second):
		t.Fatal("队列满时 Inject 阻塞了（违反非阻塞约束）")
	}
}

func TestTriggerPromptKinds(t *testing.T) {
	cases := []struct {
		kind TriggerKind
		want string
	}{
		{TriggerSchedule, "运维 agent"},
		{TriggerModelBlocked, "model_blocked"},
		{TriggerCreditLow, "积分"},
		{TriggerManual, "人工触发"},
		{TriggerKind("unknown-x"), "未知类型事件"},
	}
	for _, c := range cases {
		got := Trigger{Kind: c.kind}.Prompt()
		if !strings.Contains(got, c.want) {
			t.Fatalf("kind=%s prompt=%q 应包含 %q", c.kind, got, c.want)
		}
	}
}

func TestTriggerManualPayloadString(t *testing.T) {
	p, _ := json.Marshal("自定义巡检：看下 402 的号")
	got := Trigger{Kind: TriggerManual, Payload: p}.Prompt()
	if got != "自定义巡检：看下 402 的号" {
		t.Fatalf("manual payload 应原样作为提示，got=%q", got)
	}
}

func TestTriggerNormalizeID(t *testing.T) {
	now := time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)
	tr := Trigger{Kind: TriggerModelBlocked}
	tr.Normalize(now)
	if tr.ID == "" {
		t.Fatal("Normalize 应补齐 ID")
	}
	if !tr.At.Equal(now) {
		t.Fatal("Normalize 应补齐时间")
	}
	if !strings.HasPrefix(tr.ID, "model_blocked@") {
		t.Fatalf("ID 形状不符: %s", tr.ID)
	}
}

func TestRunConsumesTrigger(t *testing.T) {
	model := &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: "诊断完成"}}}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{Interval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go rt.Run(ctx)

	if !rt.Inject(Trigger{Kind: TriggerManual, At: time.Now()}) {
		t.Fatal("Inject 应成功")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(rt.History()) > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("事件触发后 2 秒内未产生 turn")
}
