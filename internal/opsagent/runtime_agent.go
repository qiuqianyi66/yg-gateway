// runtime_agent.go 调度与生命周期：定时巡检 + followup inbox + 取消。
//
// DSH 的 handle 语义这里只落 MVP 需要的部分：followup / cancel / whenIdle /
// 周期运行。steer/inject 的完整语义留给后续阶段，不在这里假装已实现。
package opsagent

import (
	"context"
	"strings"
	"time"
)

// triggerSiblingWindow 一轮诊断回看「同族事件」的时间窗。
// 与默认去抖窗口（5 分钟）同量级：一次上游故障通常在这个尺度内暴露多个模型。
const triggerSiblingWindow = 5 * time.Minute

// triggerSiblingLimit 提示词里最多列几个同族模型，避免把提示词撑爆。
const triggerSiblingLimit = 8

// Run 周期巡检；ctx 取消即退出（R9 回收路径）。
func (r *Runtime) Run(ctx context.Context) {
	interval := r.cfg.Interval
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	logRuntime("已启动：interval=%s model=%s session=%s", interval, r.cfg.Model, r.session.ID())
	for {
		select {
		case <-ctx.Done():
			logRuntime("停止：%v", ctx.Err())
			return
		case <-ticker.C:
			r.runOne(ctx, defaultRuntimePrompt)
		case prompt := <-r.inbox:
			if !r.runOne(ctx, prompt) {
				// 忙时刚消费的 followup 必须回队，否则用户输入被静默丢弃；
				// 队列满只能丢弃并留日志（不阻塞调度器）。
				select {
				case r.inbox <- prompt:
				default:
					logRuntime("丢弃 followup：inbox 已满")
				}
			}
		case tr := <-r.triggers.queue:
			r.runOneTrigger(ctx, tr)
		case tr := <-r.triggers.urgentQueue:
			// 人工触发独立队列：不被故障风暴挤掉。
			r.runOneTrigger(ctx, tr)
		}
	}
}

// runOne 执行一轮；返回 false 表示因上一轮在跑而跳过（调用方决定是否回队）。
func (r *Runtime) runOne(ctx context.Context, prompt string) bool {
	r.mu.Lock()
	busy := r.busy
	r.mu.Unlock()
	if busy {
		logRuntime("跳过本轮：上一轮仍在跑")
		return false
	}
	res, err := r.Turn(ctx, prompt)
	if err != nil {
		logRuntime("turn=%d outcome=%s err=%v", resTurn(res), resOutcome(res), err)
		return true
	}
	logRuntime("turn=%d outcome=%s steps=%d tools=%d", res.Turn, res.Outcome, res.Steps, res.ToolCalls)
	return true
}

func resTurn(res *TurnResult) int {
	if res == nil {
		return 0
	}
	return res.Turn
}

func resOutcome(res *TurnResult) string {
	if res == nil {
		return "nil"
	}
	return res.Outcome
}

// runOneTrigger 执行一个事件触发的 turn；忙时直接丢弃（事件已去抖，丢一轮
// 不会造成风暴，反而避免排队放大延迟）。
func (r *Runtime) runOneTrigger(ctx context.Context, tr Trigger) {
	r.mu.Lock()
	busy := r.busy
	r.mu.Unlock()
	if busy {
		logRuntime("跳过事件 turn：上一轮仍在跑 kind=%s id=%s", tr.Kind, tr.ID)
		return
	}
	logRuntime("事件触发 turn：kind=%s id=%s", tr.Kind, tr.ID)
	prompt := tr.Prompt()
	// 同族事件（2026-12-03 第 5 轮）：一次上游故障会让多个模型同时报 11102。
	// 让这一轮诊断知道「还有谁一起挂了」，避免每个模型各起一轮、各说一遍同样结论。
	if r.triggers != nil && tr.Kind == TriggerModelBlocked && tr.Scope != "" {
		if sib := r.triggers.siblings(tr.Kind, tr.Scope, triggerSiblingWindow, tr.At, triggerSiblingLimit); len(sib) > 0 {
			prompt += "。同一时段另有这些模型也报了同样事件（已去抖合并，不要逐个重复诊断）：" + strings.Join(sib, "、")
			logRuntime("事件 turn 携带同族事件 %d 个：%s", len(sib), strings.Join(sib, ","))
		}
	}
	res, err := r.turnWithTrigger(ctx, prompt, tr)
	if err != nil {
		logRuntime("事件 turn=%d outcome=%s err=%v", resTurn(res), resOutcome(res), err)
		return
	}
	logRuntime("事件 turn=%d outcome=%s steps=%d tools=%d", res.Turn, res.Outcome, res.Steps, res.ToolCalls)
}
