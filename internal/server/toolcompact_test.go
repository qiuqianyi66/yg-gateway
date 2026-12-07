package server

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// buildChatBody 造一份最小 chat 请求体（messages 由调用方给）。
func buildChatBody(t *testing.T, msgs []map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"model":    "deepseek-v4.1-flash",
		"messages": msgs,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// TestCompactToolResults 覆盖 F14 的五类放行条件与压缩本身。
func TestCompactToolResults(t *testing.T) {
	big := strings.Repeat("A", 40<<10)
	small := strings.Repeat("B", 4<<10)
	errText := `{"error":"boom","detail":"` + strings.Repeat("x", 40<<10) + `"}`
	userBig := strings.Repeat("U", 40<<10)

	cases := []struct {
		name       string
		msgs       []map[string]any
		wantParts  int
		wantSaved  bool // 期望整体变小
		checkValid bool
	}{
		{
			name: "40KB tool 压缩",
			msgs: []map[string]any{
				{"role": "user", "content": "hi"},
				{"role": "tool", "tool_call_id": "c1", "content": big},
			},
			wantParts: 1, wantSaved: true, checkValid: true,
		},
		{
			name: "小于 8KB 不动",
			msgs: []map[string]any{{"role": "tool", "content": small}},
			// parts=0 时返回原 body
		},
		{
			name: "报错原样放行",
			msgs: []map[string]any{{"role": "tool", "content": errText}},
		},
		{
			name: "非 tool 角色不动",
			msgs: []map[string]any{{"role": "user", "content": userBig}},
		},
		{
			name: "数组 content 的 text 分片",
			msgs: []map[string]any{{
				"role": "tool",
				"content": []any{
					map[string]any{"type": "text", "text": big},
				},
			}},
			wantParts: 1, wantSaved: true, checkValid: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := buildChatBody(t, tc.msgs)
			out, parts, saved := compactToolResults(body)
			if parts != tc.wantParts {
				t.Fatalf("parts=%d want %d", parts, tc.wantParts)
			}
			if parts == 0 {
				if !bytes.Equal(out, body) {
					t.Fatalf("应原样返回 body")
				}
				return
			}
			if !tc.wantSaved || len(out) >= len(body) || saved <= 0 {
				t.Fatalf("应整体变小: %d -> %d (saved=%d)", len(body), len(out), saved)
			}
			if !utf8.Valid(out) {
				t.Fatalf("压缩后不是合法 UTF-8")
			}
			var root map[string]any
			if err := json.Unmarshal(out, &root); err != nil {
				t.Fatalf("压缩后 JSON 非法: %v", err)
			}
			if !strings.Contains(string(out), toolCompactMarker) {
				t.Fatalf("缺少占位标记")
			}
			// 40KB 内容应至少省 60%（计划 F14 验收线）
			if ratio := float64(saved) / float64(len(body)); ratio < 0.6 {
				t.Fatalf("省字节比例 %.2f < 0.60", ratio)
			}
		})
	}
}

// TestCompactToolResultsIdempotent 已压缩的 body 再压一次必须原样放行。
func TestCompactToolResultsIdempotent(t *testing.T) {
	body := buildChatBody(t, []map[string]any{
		{"role": "tool", "content": strings.Repeat("A", 40<<10)},
	})
	once, parts, _ := compactToolResults(body)
	if parts != 1 {
		t.Fatalf("首次压缩 parts=%d", parts)
	}
	twice, parts2, _ := compactToolResults(once)
	if parts2 != 0 || !bytes.Equal(twice, once) {
		t.Fatalf("二次压缩应原样返回：parts=%d equal=%v", parts2, bytes.Equal(twice, once))
	}
}

// TestCompactToolResultsKeepsNonToolFields 压缩只动 tool 内容，其余消息逐字保留。
func TestCompactToolResultsKeepsNonToolFields(t *testing.T) {
	user := strings.Repeat("问", 100)
	body := buildChatBody(t, []map[string]any{
		{"role": "user", "content": user},
		{"role": "tool", "content": strings.Repeat("A", 40<<10)},
	})
	out, _, _ := compactToolResults(body)
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	msgs := root["messages"].([]any)
	if got := msgs[0].(map[string]any)["content"]; got != user {
		t.Fatalf("user 内容被改动: %v", got)
	}
	if root["model"] != "deepseek-v4.1-flash" {
		t.Fatalf("model 被改动: %v", root["model"])
	}
}

// TestCompactToolTextRuneBoundary 中文内容压缩后必须仍是合法 UTF-8（切点回退到字符边界）。
func TestCompactToolTextRuneBoundary(t *testing.T) {
	s := strings.Repeat("中文测试", 4000) // 48KB
	out, ok := compactToolText(s)
	if !ok {
		t.Fatal("应压缩")
	}
	if !utf8.ValidString(out) {
		t.Fatal("压缩结果不是合法 UTF-8")
	}
	if !strings.Contains(out, toolCompactMarker) {
		t.Fatal("缺少占位标记")
	}
	if len(out) >= len(s) {
		t.Fatalf("未变小: %d -> %d", len(s), len(out))
	}
}

// TestOutboundBodyCache 开关关闭零改动；开启后按 bodyGen 缓存并在改写后失效。
func TestOutboundBodyCache(t *testing.T) {
	bigBody := buildChatBody(t, []map[string]any{
		{"role": "tool", "content": strings.Repeat("A", 40<<10)},
	})

	off := &chatRun{h: &Handler{cfg: Config{}}, body: bigBody}
	if got := off.outboundBody(); !bytes.Equal(got, bigBody) {
		t.Fatal("开关关闭时 outboundBody 必须原样返回")
	}

	run := &chatRun{h: &Handler{cfg: Config{CompactToolResults: true}}, body: bigBody}
	first := run.outboundBody()
	if bytes.Equal(first, bigBody) {
		t.Fatal("开启后应返回压缩结果")
	}
	if second := run.outboundBody(); !bytes.Equal(first, second) {
		t.Fatal("同一 bodyGen 应命中缓存")
	}

	// 模拟降级重写：body 换掉 + gen 递增 → 缓存必须失效重算
	run.body = buildChatBody(t, []map[string]any{
		{"role": "tool", "content": strings.Repeat("C", 40<<10)},
	})
	run.bodyGen++
	third := run.outboundBody()
	if bytes.Equal(third, first) {
		t.Fatal("bodyGen 变化后应重新压缩")
	}
	if !bytes.Contains(third, []byte("sha256=")) {
		t.Fatal("新结果缺少占位信息")
	}
}
