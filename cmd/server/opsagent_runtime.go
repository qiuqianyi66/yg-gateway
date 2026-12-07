// opsagent_runtime.go 运维 agent runtime 装配（ADR-029）。
//
// 默认关闭：opsagent.agent.enabled=false 或 model 为空时返回 nil，不建目录、
// 不启动 goroutine、不调模型（零回归）。模型只走本机网关，工具只读。
package main

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"yg-gateway/internal/opsagent"
	"yg-gateway/internal/pool"
	"yg-gateway/internal/reqlog"
)

func buildOpsRuntime(cfg *Config, p *pool.Pool, rl *reqlog.Recorder) (*opsagent.Runtime, error) {
	if cfg == nil || !cfg.OpsAgent.Enabled || !cfg.OpsAgent.Agent.Enabled {
		return nil, nil
	}
	if p == nil {
		log.Printf("[opsagent-runtime] agent.enabled=true 但 pool 为空，跳过")
		return nil, nil
	}
	if cfg.OpsAgent.Agent.Model == "" {
		log.Printf("[opsagent-runtime] agent.enabled=true 但 model 为空，跳过（避免误调付费模型）")
		return nil, nil
	}
	tools, err := buildOpsRuntimeTools(cfg, p, rl)
	if err != nil {
		return nil, err
	}
	rc := cfg.OpsAgent.runtimeConfig()
	if rc.SessionDir == "" {
		rc.SessionDir = stateSibling(cfg.StateFile, "opsagent-sessions")
	}
	rt, err := opsagent.NewRuntime(rc, newGatewayRuntimeModel(cfg, cfg.OpsAgent.Agent.Model), tools,
		opsagent.RuntimeReadOnlyPolicy{}, opsRuntimePrompt)
	if err != nil {
		return nil, err
	}
	// 回写出口：默认只写日志；后续接入 alerting.Notifier 时替换这里即可。
	rt.SetChannel(opsagent.LogChannel{})
	return rt, nil
}

// opsModelBlockedHook 把 server 的模型不可用回调转成 opsagent 事件。
// runtime 为 nil 时返回 nil（不注册回调，零成本）。
// 非阻塞：Inject 队列满时直接丢弃并记日志，绝不等待。
func opsModelBlockedHook(rt *opsagent.Runtime) func(model, detail string) {
	if rt == nil {
		return nil
	}
	return func(model, detail string) {
		ok := rt.Inject(opsagent.Trigger{
			Kind:    opsagent.TriggerModelBlocked,
			Scope:   model, // 按模型分开去抖：A 触发不吞掉 B
			At:      time.Now(),
			Payload: json.RawMessage(detail),
		})
		// 注入结果必落日志：静默 false 会让「事件没触发」无从定位（2026-12-03 生产实测踩到）。
		log.Printf("[opsagent-runtime] 事件注入 model=%s ok=%v detail=%s", model, ok, detail)
	}
}

func startOpsRuntime(rt *opsagent.Runtime, ctx context.Context) {
	if rt == nil {
		return
	}
	sts := rt.Status()
	log.Printf("[opsagent-runtime] 已启用：model=%s session=%s", sts.Model, sts.SessionID)
	go rt.Run(ctx)
}

const opsRuntimePrompt = `你是 yg-gateway 的运维 agent。只读诊断，不自动改配置。
先调用 gateway_status 获取池/健康面；再按异常选择 request_stats、recent_errors、deploy_reports、unknowns。
输出四段：结论、证据（工具返回的关键数字）、风险、建议的下一步（只读验证优先）。
禁止建议或执行改配置、换号、重启、部署；这些只能作为人工建议。

注意力纪律（super-agent Stage 3）：
1. 只在有结论时说话；没有新信息就说"无变化"，不要复述已知状态。
2. 一次只问一个具体问题；不要把多个问题堆在一段里。
3. 按影响停：P0（服务不可用）才继续深挖，P1/P2 给结论即止。`
