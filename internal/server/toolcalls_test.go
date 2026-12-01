package server

import (
	"encoding/json"
	"strings"
	"testing"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/metrics"
	"yg-gateway/internal/reqlog"
)

// sseToolCall 两片工具调用流：name 只在首片，第二片只有 arguments。
const sseToolCall = `data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":""}}]},"finish_reason":null}]}

data: {"id":"c1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"p\":1}"}}]},"finish_reason":null}]}

data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}

data: [DONE]

`

// TestToolCallsStreamCounted 流式一次工具调用必须恰好记 1 次（不是按分片计数）。
//
// 牙齿：把 noteToolCalls 从 writeChunk 挪到出口/删掉 → 计数 0；去掉 per-index 去重
// 且 name 分片重复 → 计数 >1。
func TestToolCallsStreamCounted(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseToolCall, true })
	led := metrics.NewToolLedger()
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
		Tools:      led,
	})
	rec := doChat(t, h, "", `{"model":"m","stream":true,"messages":[]}`)
	if rec.Code != 200 {
		t.Fatalf("前置：流式应成功，got %d body=%s", rec.Code, rec.Body.String())
	}
	rows := led.Snapshot()
	if len(rows) != 1 || rows[0].Tool != "read_file" || rows[0].Count != 1 {
		t.Fatalf("账本 = %+v want [read_file:1]（name 只在首片，必须去重）", rows)
	}
}

// TestToolCallsNonStreamParsed 非流式从 message.tool_calls 取名字；缺名字落 unknown。
func TestToolCallsNonStreamParsed(t *testing.T) {
	led := metrics.NewToolLedger()
	var resp map[string]any
	if err := json.Unmarshal([]byte(`{"choices":[{"message":{"tool_calls":[
		{"id":"1","type":"function","function":{"name":"grep","arguments":"{}"}},
		{"id":"2","type":"function","function":{"arguments":"{}"}}]}}]}`), &resp); err != nil {
		t.Fatal(err)
	}
	recordNonStreamToolCalls(led, resp)
	rows := led.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("账本 = %+v want 2 行（grep + unknown）", rows)
	}
	if rows[0].Tool != "grep" || rows[0].Count != 1 {
		t.Errorf("首行 = %+v want grep:1（按名排序，grep < unknown）", rows[0])
	}
	if rows[1].Tool != metrics.ToolUnknown || rows[1].Count != 1 {
		t.Errorf("次行 = %+v want unknown:1（缺 name 不猜）", rows[1])
	}
}

// TestToolCallsNotWired 不注入账本时请求行为不变（零回归）。
func TestToolCallsNotWired(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) { return 200, sseToolCall, true })
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqlog.New(reqlog.Config{}),
	})
	rec := doChat(t, h, "", `{"model":"m","stream":true,"messages":[]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "read_file") {
		t.Fatalf("未注入账本不应影响透传，got %d", rec.Code)
	}
}
