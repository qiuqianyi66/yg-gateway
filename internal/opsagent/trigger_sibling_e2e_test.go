// trigger_sibling_e2e_test.go 同族事件的端到端断言：走真实 Inject →
// runOneTrigger 路径，验证第二个模型的 prompt 确实带上了第一个模型。
package opsagent

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestRunOneTriggerCarriesSiblings 两个模型先后注入，第二个 turn 的 prompt
// 必须包含第一个模型名（同族事件），且明确要求不重复诊断。
func TestRunOneTriggerCarriesSiblings(t *testing.T) {
	model := &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: "结论X"}}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{})
	now := time.Now()

	if !rt.Inject(Trigger{Kind: TriggerModelBlocked, Scope: "model-a", At: now}) {
		t.Fatal("model-a 应被接受")
	}
	if !rt.Inject(Trigger{Kind: TriggerModelBlocked, Scope: "model-b", At: now}) {
		t.Fatal("model-b 应被接受")
	}
	// 取出第二条（model-b），手动执行；model-a 仍在 lastSeenByKey 中。
	first := <-rt.triggers.queue
	second := <-rt.triggers.queue
	if first.Scope != "model-a" || second.Scope != "model-b" {
		t.Fatalf("队列顺序异常：%s, %s", first.Scope, second.Scope)
	}
	rt.runOneTrigger(context.Background(), second)

	model.mu.Lock()
	prompt := model.lastUserMsg
	model.mu.Unlock()
	if !strings.Contains(prompt, "model-a") {
		t.Fatalf("prompt 应带同族事件 model-a，实际：%s", prompt)
	}
	if !strings.Contains(prompt, "不要逐个重复诊断") {
		t.Fatalf("prompt 应要求不重复诊断，实际：%s", prompt)
	}
	if strings.Contains(prompt, "model-b") && !strings.Contains(prompt, "模型 model-b 不可用") {
		t.Fatalf("prompt 不应把自身当同族事件：%s", prompt)
	}
}

// TestRunOneTriggerNoSiblingsSingle 只有一个模型时不追加同族提示。
func TestRunOneTriggerNoSiblingsSingle(t *testing.T) {
	model := &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: "结论Y"}}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{})
	now := time.Now()
	if !rt.Inject(Trigger{Kind: TriggerModelBlocked, Scope: "solo", At: now}) {
		t.Fatal("solo 应被接受")
	}
	got := <-rt.triggers.queue
	rt.runOneTrigger(context.Background(), got)

	model.mu.Lock()
	prompt := model.lastUserMsg
	model.mu.Unlock()
	if strings.Contains(prompt, "同族") || strings.Contains(prompt, "同一时段另有") {
		t.Fatalf("单模型不应追加同族提示：%s", prompt)
	}
}
