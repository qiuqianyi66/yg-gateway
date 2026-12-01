package server

import (
	"strings"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/reqlog"
	"yg-gateway/internal/upstream"
)

func boolPtr(b bool) *bool { return &b }

// TestCapabilityMismatchRejects 目录显式 supports_tool_call=false + 请求带 tools → 400。
func TestCapabilityMismatchRejects(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseOK, true })
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	h.modelsCache.store([]upstream.ModelInfo{{ID: "cn:no-tool", SupportsToolCall: boolPtr(false)}})

	body := `{"model":"no-tool","messages":[],"tools":[{"type":"function","function":{"name":"read_file"}}]}`
	rec := doChat(t, h, "", body)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "capability_mismatch") {
		t.Fatalf("显式不支持工具调用应 400 capability_mismatch，got %d body=%s", rec.Code, rec.Body.String())
	}
}

// TestCapabilityUnknownPasses 字段缺失 / 模型不在目录 → 放行（unknown 不得判否）。
func TestCapabilityUnknownPasses(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseOK, true })
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	// 目录非空但该模型字段缺失。
	h.modelsCache.store([]upstream.ModelInfo{{ID: "cn:m"}})
	body := `{"model":"m","messages":[],"tools":[{"type":"function","function":{"name":"read_file"}}]}`
	if rec := doChat(t, h, "", body); rec.Code != 200 {
		t.Fatalf("能力未知必须放行，got %d body=%s", rec.Code, rec.Body.String())
	}
	// 冷缓存（快照空）也必须放行。
	h2 := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	if rec := doChat(t, h2, "", body); rec.Code != 200 {
		t.Fatalf("目录未拉到必须放行，got %d", rec.Code)
	}
}

// TestModelsEmitsExplicitFalse 显式 false 必须落库（此前 bool 字段只能 emit true，
// 「显式不支持」被吞成「未知」，预检永远触发不了）。
func TestModelsEmitsExplicitFalse(t *testing.T) {
	entry := applyModelInfoFields(map[string]any{"id": "x"}, upstream.ModelInfo{SupportsToolCall: boolPtr(false)})
	v, has := entry["supports_tool_call"]
	if !has || v != false {
		t.Fatalf("显式 false 必须透出，got %v (has=%v)", v, has)
	}
	// 缺失仍是省略。
	entry2 := applyModelInfoFields(map[string]any{"id": "y"}, upstream.ModelInfo{})
	if _, has := entry2["supports_tool_call"]; has {
		t.Fatal("上游未声明不得编造 supports_tool_call")
	}
}

// TestModelsWithoutToolsUnchanged 不带 tools[] 的请求不受预检影响（零误伤）。
func TestCapabilityNoToolsUnaffected(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseOK, true })
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	h.modelsCache.store([]upstream.ModelInfo{{ID: "cn:no-tool", SupportsToolCall: boolPtr(false)}})
	if rec := doChat(t, h, "", `{"model":"no-tool","messages":[]}`); rec.Code != 200 {
		t.Fatalf("不带 tools 不应被拦，got %d body=%s", rec.Code, rec.Body.String())
	}
}
