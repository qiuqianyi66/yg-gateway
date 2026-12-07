// trigger_prune_test.go 补 accept 的 ID 清理分支与 LogChannel 出口。
package opsagent

import (
	"context"
	"testing"
	"time"
)

// TestAcceptPrunesOldIDs 塞超过 256 条已过期 ID，断言清理后不超过阈值。
func TestAcceptPrunesOldIDs(t *testing.T) {
	s := newTriggerState()
	// 保留期是两倍最大去抖窗口（120 分钟），用 3 小时前的 ID 才会被清理。
	base := time.Now().Add(-3 * time.Hour)
	// 直接写入 300 条过期 ID（绕过 accept 的去抖，专测清理逻辑）。
	s.mu.Lock()
	for i := 0; i < 300; i++ {
		s.seen[string(rune('a'+i%26))+time.Duration(i).String()] = base
	}
	s.mu.Unlock()

	// 一条新事件触发清理：seen 超 256 且旧条目都在两倍最大窗口外。
	mustAccept(t, s, Trigger{ID: "fresh", Kind: TriggerManual, At: time.Now()}, time.Now())
	s.mu.Lock()
	n := len(s.seen)
	s.mu.Unlock()
	if n > 256 {
		t.Fatalf("清理后 seen=%d，应 ≤256", n)
	}
	if n == 0 {
		t.Fatal("新事件本身应保留在 seen 里")
	}
}

// TestLogChannelSend 默认通道只写日志；断言不 panic 且返回 nil。
func TestLogChannelSend(t *testing.T) {
	c := LogChannel{}
	msg := ChannelMessage{Turn: 1, Trigger: &Trigger{Kind: TriggerManual}, Outcome: RuntimeOutcomeSuccess, Content: "ok"}
	if err := c.Send(context.Background(), msg); err != nil {
		t.Fatalf("LogChannel.Send 不应返回错误: %v", err)
	}
}
