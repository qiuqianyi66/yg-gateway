// trigger_urgent_test.go 人工触发独立队列：故障风暴不挤掉人工诊断。
package opsagent

import (
	"testing"
	"time"
)

// TestManualBypassesFullQueue 主队列塞满后，manual 仍能注入。
func TestManualBypassesFullQueue(t *testing.T) {
	rt := newRuntimeForTest(t, &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: "ok"}}, nil, RuntimeConfig{})
	// 直接塞满主队列，模拟故障风暴。
	for i := 0; i < triggerQueueSize; i++ {
		rt.triggers.queue <- Trigger{ID: "fill-" + string(rune('a'+i)), Kind: TriggerModelBlocked}
	}
	if !rt.Inject(Trigger{Kind: TriggerManual, At: time.Now()}) {
		t.Fatal("主队列满时人工触发不应被丢弃")
	}
	if rt.Inject(Trigger{Kind: TriggerModelBlocked, At: time.Now()}) {
		t.Fatal("主队列满时模型事件应被丢弃")
	}
	// 人工队列里的内容应能被 Run 消费（这里只验证入队，消费路径已在 Run 测试覆盖）。
	select {
	case tr := <-rt.triggers.urgentQueue:
		if tr.Kind != TriggerManual {
			t.Fatalf("urgentQueue 里应是 manual，实际 %s", tr.Kind)
		}
	default:
		t.Fatal("urgentQueue 应有刚注入的 manual 事件")
	}
}

// TestUrgentQueueCapacity 人工队列自身满时按契约丢弃，不阻塞。
func TestUrgentQueueCapacity(t *testing.T) {
	rt := newRuntimeForTest(t, &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: "ok"}}, nil, RuntimeConfig{})
	now := time.Now()
	// 30 秒去抖窗口：用不同 Scope 绕过去抖（manual 的 Scope 为空，改用间隔）。
	// 直接往 urgentQueue 填满，验证 Inject 的丢弃分支不阻塞。
	for i := 0; i < triggerUrgentQueueSize; i++ {
		rt.triggers.urgentQueue <- Trigger{ID: "u-" + string(rune('a'+i)), Kind: TriggerManual}
	}
	done := make(chan bool, 1)
	go func() {
		// 去抖会先挡（同 Kind 30 秒内），这里只断言调用不阻塞、有返回值。
		done <- rt.Inject(Trigger{Kind: TriggerManual, At: now})
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Inject 不应阻塞")
	}
}
