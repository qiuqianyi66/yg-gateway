// runtime_empty_test.go 空结论语义：诊断没有产出必须可见，不能被静默吞掉。
package opsagent

import (
	"context"
	"encoding/json"
	"testing"
)

// TestEmptyConclusionIsError 模型空结论（无正文、无工具调用）必须判 error。
func TestEmptyConclusionIsError(t *testing.T) {
	model := &fakeRuntimeModel{repeat: &RuntimeModelResponse{Content: ""}}
	rt := newRuntimeForTest(t, model, nil, RuntimeConfig{})
	res, err := rt.turn(context.Background(), "test", nil)
	if res.Outcome != RuntimeOutcomeError {
		t.Fatalf("空结论应判 error，实际 %s", res.Outcome)
	}
	if err == nil {
		t.Fatal("应返回错误")
	}
}

// TestEmptyLastStepKeepsPriorConclusion 前面已有结论时，最后一步空转仍算成功。
func TestEmptyLastStepKeepsPriorConclusion(t *testing.T) {
	model := &fakeRuntimeModel{responses: []RuntimeModelResponse{
		{Content: "已确认是 11102", ToolCalls: []RuntimeToolCall{{ID: "c1", Name: "gateway_status"}}},
		{Content: ""},
	}}
	reg, err := NewRuntimeToolRegistry(testTool("gateway_status", true, func(context.Context, json.RawMessage) (string, error) {
		return "ok", nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	rt := newRuntimeForTest(t, model, reg, RuntimeConfig{MaxSteps: 4})
	res, err := rt.turn(context.Background(), "test", nil)
	if err != nil {
		t.Fatalf("应成功: %v", err)
	}
	if res.Outcome != RuntimeOutcomeSuccess || res.Content != "已确认是 11102" {
		t.Fatalf("outcome=%s content=%q", res.Outcome, res.Content)
	}
}
