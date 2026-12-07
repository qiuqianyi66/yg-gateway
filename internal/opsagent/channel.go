// channel.go 回写出口（super-agent 引进 Stage 2）。
//
// 为什么需要（2026-12-02）：诊断结果现在只能 log.Printf，埋在日志里人看不到。
// 本文件给 Runtime 一个可选出口：turn 结束后把四段结论交给 Channel 实现，
// 由 cmd/server 决定是写日志、走 alerting.Notifier 还是进面板。
//
// 两条硬约束：
//  1. 注意力纪律：只在 outcome=success 且正文非空时发；无异常不输出「一切正常」；
//  2. 失败不影响 turn：Channel 错误只记日志，不改 turn 的 Outcome。
package opsagent

import (
	"context"
	"log"
	"strings"
	"time"
)

// channelSendTimeout 单次回写超时。Channel 不得拖住 turn 收尾。
const channelSendTimeout = 10 * time.Second

// ChannelMessage 一次 turn 的回写内容。
type ChannelMessage struct {
	TurnID  string       `json:"turn_id"`
	Turn    int          `json:"turn"`
	Trigger *Trigger     `json:"trigger,omitempty"`
	Outcome string       `json:"outcome"`
	Content string       `json:"content,omitempty"`
	Usage   RuntimeUsage `json:"usage"`
	Error   string       `json:"error,omitempty"`
}

// ShouldEmit 注意力纪律：成功且正文非空才发；失败也发（需要人知道），
// 但空正文的成功 turn 不发。
func (m ChannelMessage) ShouldEmit() bool {
	if m.Outcome == RuntimeOutcomeSuccess {
		return strings.TrimSpace(m.Content) != ""
	}
	return true
}

// Channel 回写出口。
type Channel interface {
	Send(ctx context.Context, msg ChannelMessage) error
}

// LogChannel 默认实现：写日志，行为与改造前一致。
type LogChannel struct{}

// Send 实现 Channel。空正文成功 turn 不发（注意力纪律）。
func (LogChannel) Send(_ context.Context, msg ChannelMessage) error {
	if !msg.ShouldEmit() {
		return nil
	}
	if msg.Error != "" {
		log.Printf("[opsagent-channel] turn=%d outcome=%s err=%s",
			msg.Turn, msg.Outcome, msg.Error)
		return nil
	}
	log.Printf("[opsagent-channel] turn=%d outcome=%s\n%s",
		msg.Turn, msg.Outcome, msg.Content)
	return nil
}

// SetChannel 注入回写出口；nil 表示不发（默认）。
func (r *Runtime) SetChannel(c Channel) {
	r.mu.Lock()
	r.channel = c
	r.mu.Unlock()
}

// emit 把一轮结果交给 Channel。同步但限时；错误只记日志。
func (r *Runtime) emit(res *TurnResult, tr *Trigger) {
	r.mu.Lock()
	c := r.channel
	r.mu.Unlock()
	if c == nil || res == nil {
		return
	}
	msg := ChannelMessage{
		TurnID:  r.session.ID(),
		Turn:    res.Turn,
		Trigger: tr,
		Outcome: res.Outcome,
		Content: res.Content,
		Usage:   res.Usage,
		Error:   res.Error,
	}
	if !msg.ShouldEmit() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), channelSendTimeout)
	defer cancel()
	if err := c.Send(ctx, msg); err != nil {
		logRuntime("Channel 回写失败 turn=%d: %v", res.Turn, err)
	}
}
