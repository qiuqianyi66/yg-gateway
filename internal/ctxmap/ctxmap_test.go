package ctxmap

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func mustAnalyze(t *testing.T, raw string) *Map {
	t.Helper()
	m, err := Analyze([]byte(raw))
	if err != nil {
		t.Fatalf("Analyze 失败: %v", err)
	}
	return m
}

func TestAnalyzeBasicKinds(t *testing.T) {
	raw := `{
		"model":"deepseek-v4.1-flash",
		"system":"你是编码助手。",
		"tools":[{"type":"function","function":{"name":"read_file"}},{"type":"function","function":{"name":"grep"}}],
		"messages":[
			{"role":"user","content":"读一下 main.go"},
			{"role":"assistant","content":"好的"},
			{"role":"tool","content":"package main ..."},
			{"role":"user","content":"继续"}
		]
	}`
	m := mustAnalyze(t, raw)

	if m.MessageCount != 4 {
		t.Fatalf("MessageCount = %d, want 4", m.MessageCount)
	}
	if m.ToolCount != 2 {
		t.Fatalf("ToolCount = %d, want 2", m.ToolCount)
	}
	if m.ByKind[KindSystem].Tokens == 0 {
		t.Fatal("system 未被统计")
	}
	if m.ByKind[KindUser].Blocks != 2 {
		t.Fatalf("user 块数 = %d, want 2", m.ByKind[KindUser].Blocks)
	}
	if m.ByKind[KindAssistant].Blocks != 1 {
		t.Fatalf("assistant 块数 = %d, want 1", m.ByKind[KindAssistant].Blocks)
	}
	if m.ByKind[KindTool].Blocks != 1 {
		t.Fatalf("tool 块数 = %d, want 1", m.ByKind[KindTool].Blocks)
	}
	if m.ByKind[KindToolsDef].Blocks != 1 {
		t.Fatalf("tools_def 块数 = %d, want 1", m.ByKind[KindToolsDef].Blocks)
	}
	if m.TotalTokens <= 0 {
		t.Fatal("TotalTokens 应 > 0")
	}
}

func TestZonePartition(t *testing.T) {
	// 10 条消息：index 0 -> rel 0.0（head），index 5 -> rel 0.555（mid），index 9 -> rel 1.0（tail）
	var sb strings.Builder
	sb.WriteString(`{"messages":[`)
	for i := 0; i < 10; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"role":"user","content":"msg-%d"}`, i)
	}
	sb.WriteString(`]}`)
	m := mustAnalyze(t, sb.String())

	// 第一条必在 head，最后一条必在 tail。
	if m.Blocks[0].Zone != ZoneHead {
		t.Fatalf("首条 zone = %s, want head", m.Blocks[0].Zone)
	}
	if m.Blocks[len(m.Blocks)-1].Zone != ZoneTail {
		t.Fatalf("末条 zone = %s, want tail", m.Blocks[len(m.Blocks)-1].Zone)
	}
	// 中间应有 8 条落 mid。
	if m.ByZone[ZoneMid].Blocks != 8 {
		t.Fatalf("mid 块数 = %d, want 8", m.ByZone[ZoneMid].Blocks)
	}
}

func TestMidHeavyDetection(t *testing.T) {
	// 构造一条「中段塞满 tool 结果、头尾很小」的请求：mid 应 > 60%。
	big := strings.Repeat("x", 20000)
	raw := `{
		"system":"sys",
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"tool","content":"` + big + `"},
			{"role":"tool","content":"` + big + `"},
			{"role":"tool","content":"` + big + `"},
			{"role":"assistant","content":"ok"}
		]
	}`
	m := mustAnalyze(t, raw)
	if !m.MidHeavy {
		t.Fatalf("应判定中段过重，实际 mid_pct=%.2f", m.MidPct)
	}
	if m.MidPct <= 60 {
		t.Fatalf("mid_pct = %.2f, want > 60", m.MidPct)
	}
}

func TestNotMidHeavyWhenBalanced(t *testing.T) {
	// 头尾各一条大消息、中间三条小消息：mid 不应过重。
	big := strings.Repeat("y", 20000)
	raw := `{
		"system":"` + big + `",
		"messages":[
			{"role":"user","content":"a"},
			{"role":"assistant","content":"b"},
			{"role":"user","content":"c"},
			{"role":"assistant","content":"d"},
			{"role":"user","content":"` + big + `"}
		]
	}`
	m := mustAnalyze(t, raw)
	if m.MidHeavy {
		t.Fatalf("不应判定中段过重，实际 mid_pct=%.2f", m.MidPct)
	}
}

func TestInvalidJSON(t *testing.T) {
	if _, err := Analyze([]byte(`not json`)); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
	if _, err := Analyze([]byte(`[1,2,3]`)); err == nil {
		t.Fatal("顶层数组应返回错误")
	}
}

func TestImageCostedFixed(t *testing.T) {
	// 一张 data URL 图片按 1450 token 计，不按 base64 字符长度计。
	img := "data:image/png;base64," + strings.Repeat("A", 100000)
	raw := `{"messages":[{"role":"user","content":[{"type":"text","text":"看图"},{"type":"image_url","image_url":{"url":"` + img + `"}}]}]}`
	m := mustAnalyze(t, raw)
	// 文本 ~ 2 token + 图片 1450 + 少量结构；应远小于 100000*0.38。
	if m.TotalTokens > 3000 {
		t.Fatalf("图片应按固定成本计，实际 TotalTokens=%d", m.TotalTokens)
	}
	if m.TotalTokens < 1000 {
		t.Fatalf("图片固定成本未计入，实际 TotalTokens=%d", m.TotalTokens)
	}
}

func TestStringOutput(t *testing.T) {
	m := mustAnalyze(t, `{"system":"s","messages":[{"role":"user","content":"u"}]}`)
	out := m.String()
	for _, want := range []string{"总 token:", "按类型:", "按位置:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺少 %q：\n%s", want, out)
		}
	}
}

func TestJSONRoundTrip(t *testing.T) {
	m := mustAnalyze(t, `{"system":"s","messages":[{"role":"user","content":"u"}]}`)
	if _, err := json.Marshal(m); err != nil {
		t.Fatalf("Marshal 失败: %v", err)
	}
}
