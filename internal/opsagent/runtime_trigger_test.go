// runtime_trigger_test.go 补 runOneTrigger 的忙丢弃/失败分支与 Channel 的
// 空正文成功、错误分支。
package opsagent

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunOneTriggerBusyDrops(t *testing.T) {
	model := &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: "不应被调用"}}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{})
	rt.busy = true
	t.Cleanup(func() { rt.busy = false })

	rt.runOneTrigger(context.Background(), Trigger{Kind: TriggerManual, At: time.Now()})
	if model.calls != 0 {
		t.Fatalf("忙时应直接丢弃，实际调了模型 %d 次", model.calls)
	}
}

func TestRunOneTriggerErrorLogs(t *testing.T) {
	model := &fakeRuntimeModel{err: errors.New("upstream 402")}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{})
	rt.runOneTrigger(context.Background(), Trigger{Kind: TriggerManual, At: time.Now()})
	if model.calls != 1 {
		t.Fatalf("应调用一次模型，实际 %d 次", model.calls)
	}
}

func TestLogChannelSendError(t *testing.T) {
	c := LogChannel{}
	msg := ChannelMessage{Turn: 2, Outcome: RuntimeOutcomeError, Error: "boom"}
	if err := c.Send(context.Background(), msg); err != nil {
		t.Fatalf("错误分支不应返回错误: %v", err)
	}
}

func TestLogChannelSendEmptySuccess(t *testing.T) {
	c := LogChannel{}
	msg := ChannelMessage{Turn: 3, Outcome: RuntimeOutcomeSuccess, Content: ""}
	if err := c.Send(context.Background(), msg); err != nil {
		t.Fatalf("空正文成功应静默: %v", err)
	}
}
