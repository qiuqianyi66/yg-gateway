// opsagent_trigger_wiring_test.go 事件出口的装配层测试。
package main

import (
	"path/filepath"
	"testing"
	"time"

	"yg-gateway/internal/opsagent"
)

func TestOpsModelBlockedHookNil(t *testing.T) {
	if h := opsModelBlockedHook(nil); h != nil {
		t.Fatal("nil runtime 应返回 nil（不注册回调）")
	}
}

func TestOpsModelBlockedHookInjectsTrigger(t *testing.T) {
	cfg := &Config{StateFile: filepath.Join(t.TempDir(), "state.json")}
	cfg.OpsAgent.Enabled = true
	cfg.OpsAgent.Agent.Enabled = true
	cfg.OpsAgent.Agent.Model = "free"
	p, err := newPool(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := buildOpsRuntime(cfg, p, nil)
	if err != nil || rt == nil {
		t.Fatalf("buildOpsRuntime: rt=%v err=%v", rt, err)
	}
	defer rt.Close()

	h := opsModelBlockedHook(rt)
	h("glm-5.3", `{"model":"glm-5.3","count":1}`)

	// 同 Kind 同 Scope 在去抖窗口内应被拒绝（hook 第一次已成功入队）。
	// 时间 +10s 避开同秒 ID 幂等，确保测的是去抖而不是幂等。
	if rt.Inject(opsagent.Trigger{Kind: opsagent.TriggerModelBlocked, Scope: "glm-5.3", At: time.Now().Add(10 * time.Second)}) {
		t.Fatal("同 Kind 同 Scope 应被去抖，说明 hook 第一次已成功入队")
	}
	// 不同 Scope 是新作用域，不应被上一次去抖挡住（2026-12-03 第 1 轮迭代语义）。
	if !rt.Inject(opsagent.Trigger{Kind: opsagent.TriggerModelBlocked, Scope: "kimi-k3", At: time.Now().Add(10 * time.Second)}) {
		t.Fatal("不同 Scope 不应被去抖")
	}
}

func TestOpsModelBlockedHookNullRuntimeNoop(t *testing.T) {
	h := opsModelBlockedHook(nil)
	if h != nil {
		t.Fatal("nil runtime 的 hook 应为 nil")
	}
}
