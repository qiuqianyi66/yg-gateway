package opsagent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordChannel 记录收到的消息，便于断言。
type recordChannel struct {
	mu   sync.Mutex
	msgs []ChannelMessage
	err  error
}

func (c *recordChannel) Send(_ context.Context, msg ChannelMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, msg)
	return c.err
}

func (c *recordChannel) snapshot() []ChannelMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ChannelMessage, len(c.msgs))
	copy(out, c.msgs)
	return out
}

func TestShouldEmit(t *testing.T) {
	cases := []struct {
		outcome string
		content string
		want    bool
	}{
		{RuntimeOutcomeSuccess, "有结论", true},
		{RuntimeOutcomeSuccess, "", false},
		{RuntimeOutcomeSuccess, "   \n\t ", false},
		{RuntimeOutcomeError, "", true},
		{RuntimeOutcomeTimeout, "", true},
		{RuntimeOutcomeCanceled, "", true},
	}
	for _, c := range cases {
		got := ChannelMessage{Outcome: c.outcome, Content: c.content}.ShouldEmit()
		if got != c.want {
			t.Fatalf("outcome=%s content=%q: got %v want %v", c.outcome, c.content, got, c.want)
		}
	}
}

func TestTurnEmitsToChannel(t *testing.T) {
	ch := &recordChannel{}
	rt := newRuntimeForTest(t, &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: "池健康"}}},
		nil, RuntimeConfig{})
	rt.SetChannel(ch)
	if _, err := rt.Turn(context.Background(), "巡检"); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	msgs := ch.snapshot()
	if len(msgs) != 1 {
		t.Fatalf("应收到 1 条消息，实际 %d", len(msgs))
	}
	if msgs[0].Content != "池健康" {
		t.Fatalf("内容不符: %q", msgs[0].Content)
	}
	if msgs[0].Outcome != RuntimeOutcomeSuccess {
		t.Fatalf("outcome 不符: %s", msgs[0].Outcome)
	}
}

// TestTurnEmptyConclusionEmitsError 空结论判 error 并回写（2026-12-03 语义变更）：
// 诊断没有产出必须可见，不能因为「成功且正文为空不发」被静默吞掉。
func TestTurnEmptyConclusionEmitsError(t *testing.T) {
	ch := &recordChannel{}
	rt := newRuntimeForTest(t, &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: ""}}},
		nil, RuntimeConfig{})
	rt.SetChannel(ch)
	if _, err := rt.Turn(context.Background(), "巡检"); err == nil {
		t.Fatal("空结论应返回错误")
	}
	msgs := ch.snapshot()
	if len(msgs) != 1 {
		t.Fatalf("空结论应回写 1 条失败消息，实际 %d", len(msgs))
	}
	if msgs[0].Outcome != RuntimeOutcomeError {
		t.Fatalf("outcome 应为 error，实际 %s", msgs[0].Outcome)
	}
	if !strings.Contains(msgs[0].Error, "空结论") {
		t.Fatalf("错误应说明空结论，实际 %q", msgs[0].Error)
	}
}

func TestTurnEmitsOnError(t *testing.T) {
	ch := &recordChannel{}
	rt := newRuntimeForTest(t, &fakeRuntimeModel{err: errors.New("upstream 503")}, nil, RuntimeConfig{})
	rt.SetChannel(ch)
	if _, err := rt.Turn(context.Background(), "巡检"); err == nil {
		t.Fatal("应返回错误")
	}
	msgs := ch.snapshot()
	if len(msgs) != 1 {
		t.Fatalf("错误 turn 应回写 1 条，实际 %d", len(msgs))
	}
	if msgs[0].Error == "" {
		t.Fatal("错误消息应带 Error")
	}
}

func TestChannelErrorDoesNotChangeOutcome(t *testing.T) {
	ch := &recordChannel{err: errors.New("webhook 500")}
	rt := newRuntimeForTest(t, &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: "ok"}}},
		nil, RuntimeConfig{})
	rt.SetChannel(ch)
	res, err := rt.Turn(context.Background(), "巡检")
	if err != nil {
		t.Fatalf("Channel 错误不应让 Turn 失败: %v", err)
	}
	if res.Outcome != RuntimeOutcomeSuccess {
		t.Fatalf("outcome 应保持 success，实际 %s", res.Outcome)
	}
}

func TestTurnWithTriggerRecordsTrigger(t *testing.T) {
	ch := &recordChannel{}
	rt := newRuntimeForTest(t, &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: "诊断完成"}}},
		nil, RuntimeConfig{})
	rt.SetChannel(ch)
	tr := Trigger{Kind: TriggerModelBlocked, At: time.Now()}
	if _, err := rt.turnWithTrigger(context.Background(), tr.Prompt(), tr); err != nil {
		t.Fatalf("turnWithTrigger: %v", err)
	}
	msgs := ch.snapshot()
	if len(msgs) != 1 {
		t.Fatalf("应收到 1 条，实际 %d", len(msgs))
	}
	if msgs[0].Trigger == nil || msgs[0].Trigger.Kind != TriggerModelBlocked {
		t.Fatalf("回写应携带触发事件，实际 %+v", msgs[0].Trigger)
	}
}

func TestSetChannelNil(t *testing.T) {
	rt := newRuntimeForTest(t, &fakeRuntimeModel{responses: []RuntimeModelResponse{{Content: "ok"}}},
		nil, RuntimeConfig{})
	rt.SetChannel(nil)
	if _, err := rt.Turn(context.Background(), "巡检"); err != nil {
		t.Fatalf("nil channel 不应影响 Turn: %v", err)
	}
}
