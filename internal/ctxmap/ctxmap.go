// ctxmap 上下文构成分析：把一条 LLM 请求切成信息块，统计 token 在
// 「类型 × 位置」两个维度上的分布。
//
// 为什么需要（2026-12-02）：Lost in the Middle (arXiv 2307.03172) 实测
// U 型曲线——关键信息落在输入中段时，GPT-3.5-Turbo 的多文档 QA 准确率
// 53.8%，比完全不给文档的闭卷 56.1% 还低；扩展到 16K 的版本曲线几乎重合。
// 但网关侧此前只有总数（estimted tokens），没有任何「token 花在哪个位置」
// 的结构信息，导致：
//  1. 无法判断一条 42 万 token 的 DSH 请求里，是 tool 结果占大头还是
//     用户输入占大头——前者可裁剪，后者不能动；
//  2. 无法判断关键信息（system 约束、最新用户指令）是否落在中段衰减区；
//  3. 任何上下文压缩/编排策略都只能凭直觉，无法用数据裁决。
//
// 本包只做只读分析，不改请求、不发上游、不参与路由与护栏。它与
// internal/server/count_tokens.go 的估算口径同源（CJK 1 / 其余 0.38 /
// 结构 0.10 / 图 1450），但刻意复制了一份常量而不跨包引用：ctxmap 要能被
// cmd 下的独立 CLI 使用，不能反向依赖 server。
package ctxmap

import (
	"encoding/json"
	"fmt"
	"strings"
)

// token 估算常量，与 internal/server/count_tokens.go 保持同源。
// 数值来源见该文件注释（2026-11-26 真机校准）。
const (
	textTokenPermille   = 380  // 非 CJK 字符：0.38 token/字符
	structTokenPermille = 100  // JSON 结构字节：0.10 token/字节
	imageTokenCost      = 1450 // 单张图片固定视觉成本
)

// Kind 信息块类型。
type Kind string

const (
	KindSystem    Kind = "system"
	KindUser      Kind = "user"
	KindAssistant Kind = "assistant"
	KindTool      Kind = "tool"
	KindToolsDef  Kind = "tools_def"
	KindUnknown   Kind = "unknown"
)

// Zone 位置分区（按消息序列的相对位置）。
type Zone string

const (
	ZoneHead Zone = "head" // 前 10%
	ZoneMid  Zone = "mid"  // 中 80%
	ZoneTail Zone = "tail" // 后 10%
)

// Block 一条消息（或 tools 定义）的概要。
type Block struct {
	Index   int     `json:"index"`   // 消息序号；tools 定义固定 -1
	Kind    Kind    `json:"kind"`    // 类型
	Bytes   int     `json:"bytes"`   // 原始字节
	Tokens  int     `json:"tokens"`  // 估算 token
	RelPos  float64 `json:"rel_pos"` // 0=最前 1=最后
	Zone    Zone    `json:"zone"`
	Preview string  `json:"preview"` // 前 60 字符，便于人眼识别
}

// Stat 一个维度的聚合。
type Stat struct {
	Tokens int     `json:"tokens"`
	Blocks int     `json:"blocks"`
	Pct    float64 `json:"pct"`
}

// Map 一条请求的完整分析结果。
type Map struct {
	TotalTokens  int           `json:"total_tokens"`
	TotalBytes   int           `json:"total_bytes"`
	MessageCount int           `json:"message_count"`
	ToolCount    int           `json:"tool_count"`
	Blocks       []Block       `json:"blocks"`
	ByKind       map[Kind]Stat `json:"by_kind"`
	ByZone       map[Zone]Stat `json:"by_zone"`
	MidHeavy     bool          `json:"mid_heavy"` // 中段承载 > 60% token
	MidPct       float64       `json:"mid_pct"`
}

// MidHeavyThreshold 中段承载比例超过该值即视为「中间过重」。
// 取值依据：Lost in the Middle 的 U 型曲线在输入中段最差；若一半以上的
// token 都在中段，则模型有效注意力覆盖不到大部分内容。60% 是经验初值，
// 后续用真实流量 + 准确率对照校准。
const MidHeavyThreshold = 0.60

// Analyze 解析一条请求体并返回构成分析。
// 宽容语义：整体 JSON 非法才返回错误；单条消息形态异常按 unknown 计。
func Analyze(body []byte) (*Map, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("请求体不是合法 JSON 对象: %w", err)
	}

	m := &Map{
		ByKind: map[Kind]Stat{},
		ByZone: map[Zone]Stat{},
	}

	// tools 定义单独成块：DSH 这类 coding agent 的 tools schema 可达几十 KB，
	// 它逻辑上属于「头部」（随 system 一起喂给模型）。
	if raw, ok := root["tools"]; ok && len(raw) > 0 {
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
			m.ToolCount = len(arr)
			b := blockFromRaw(-1, KindToolsDef, raw, 0)
			m.Blocks = append(m.Blocks, b)
			m.add(b)
		}
	}

	var msgs []json.RawMessage
	if raw, ok := root["messages"]; ok {
		// 忽略：messages 不是数组时 MessageCount 记 0（分析工具不因畸形输入报错）
		_ = json.Unmarshal(raw, &msgs)
	}
	m.MessageCount = len(msgs)

	// system 既可能是顶层字段（OpenAI 风格），也可能是一条 role=system 的消息。
	if raw, ok := root["system"]; ok && len(raw) > 0 {
		b := blockFromRaw(-2, KindSystem, raw, 0)
		m.Blocks = append(m.Blocks, b)
		m.add(b)
	}

	denom := len(msgs) - 1
	if denom < 1 {
		denom = 1
	}
	for i, rawMsg := range msgs {
		kind := KindUnknown
		var head struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(rawMsg, &head) == nil {
			switch strings.ToLower(head.Role) {
			case "system":
				kind = KindSystem
			case "user":
				kind = KindUser
			case "assistant":
				kind = KindAssistant
			case "tool", "function":
				kind = KindTool
			default:
				kind = KindUnknown
			}
		}
		rel := float64(i) / float64(denom)
		b := blockFromRaw(i, kind, rawMsg, rel)
		m.Blocks = append(m.Blocks, b)
		m.add(b)
	}

	m.finish()
	return m, nil
}

// add 把块累加进两个维度的聚合。
func (m *Map) add(b Block) {
	m.TotalTokens += b.Tokens
	m.TotalBytes += b.Bytes

	s := m.ByKind[b.Kind]
	s.Tokens += b.Tokens
	s.Blocks++
	m.ByKind[b.Kind] = s

	z := m.ByZone[b.Zone]
	z.Tokens += b.Tokens
	z.Blocks++
	m.ByZone[b.Zone] = z
}

// finish 归一化百分比并判定中间是否过重。
func (m *Map) finish() {
	if m.TotalTokens > 0 {
		for k, s := range m.ByKind {
			s.Pct = float64(s.Tokens) / float64(m.TotalTokens) * 100
			m.ByKind[k] = s
		}
		for k, s := range m.ByZone {
			s.Pct = float64(s.Tokens) / float64(m.TotalTokens) * 100
			m.ByZone[k] = s
		}
	}
	mid := m.ByZone[ZoneMid]
	m.MidPct = mid.Pct
	m.MidHeavy = mid.Pct > MidHeavyThreshold*100
}

// blockFromRaw 从原始 JSON 片段构造 Block。估算走 walkEst。
func blockFromRaw(idx int, kind Kind, raw json.RawMessage, rel float64) Block {
	var v any
	// 忽略：非法 JSON 走 nil 分支，按原始字节长度估算（分析工具不因畸形输入报错）
	_ = json.Unmarshal(raw, &v)
	var est estBreakdown
	walkEst(v, &est)
	tokens := est.tokens()

	preview := strings.TrimSpace(string(raw))
	if len(preview) > 60 {
		preview = preview[:60]
	}
	// 截断可能切断多字节字符，回退到合法边界。
	preview = strings.ToValidUTF8(preview, "")

	return Block{
		Index:   idx,
		Kind:    kind,
		Bytes:   len(raw),
		Tokens:  tokens,
		RelPos:  rel,
		Zone:    zoneOf(rel),
		Preview: preview,
	}
}

// zoneOf 按相对位置分头/中/尾。tools 定义与顶层 system 传 rel=0 落头部。
func zoneOf(rel float64) Zone {
	switch {
	case rel <= 0.10:
		return ZoneHead
	case rel >= 0.90:
		return ZoneTail
	default:
		return ZoneMid
	}
}

// estBreakdown 与 internal/server/count_tokens.go 的 estBreakdown 同构。
type estBreakdown struct {
	Wide        int
	Other       int
	Images      int
	Bytes       int
	StructBytes int
}

func (b *estBreakdown) addString(s string) {
	if strings.HasPrefix(s, "data:image/") {
		b.Images++
		b.Bytes += len(s)
		return
	}
	b.Bytes += len(s)
	for _, r := range s {
		if r >= 0x2E80 {
			b.Wide++
		} else {
			b.Other++
		}
	}
}

func (b estBreakdown) tokens() int {
	return b.Wide + (b.Other*textTokenPermille+999)/1000 +
		(b.StructBytes*structTokenPermille+999)/1000 + b.Images*imageTokenCost
}

// walkEst 遍历任意 JSON 值，把字符串叶子计入估算，其余字节计为结构字节。
func walkEst(v any, b *estBreakdown) {
	switch t := v.(type) {
	case string:
		b.addString(t)
	case []any:
		for _, e := range t {
			walkEst(e, b)
		}
	case map[string]any:
		// Anthropic 裸 base64 图片源按固定视觉成本计。
		if t["type"] == "base64" {
			if data, ok := t["data"].(string); ok && len(data) > 0 {
				b.Images++
				b.Bytes += len(data)
				return
			}
		}
		for _, e := range t {
			walkEst(e, b)
		}
	case float64, bool, nil:
		// 数值/布尔/空值本身不是模型看到的文本主体，只计结构开销。
	case json.Number:
		// 同上
	}
}

// String 人类可读的简报，供 CLI 直接打印。
func (m *Map) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "总 token: %d  (字节 %d，消息 %d 条，tools %d 个)\n",
		m.TotalTokens, m.TotalBytes, m.MessageCount, m.ToolCount)
	sb.WriteString("按类型: ")
	order := []Kind{KindSystem, KindUser, KindAssistant, KindTool, KindToolsDef, KindUnknown}
	first := true
	for _, k := range order {
		if s, ok := m.ByKind[k]; ok && s.Tokens > 0 {
			if !first {
				sb.WriteString(" | ")
			}
			first = false
			fmt.Fprintf(&sb, "%s %.1f%% (%d)", k, s.Pct, s.Tokens)
		}
	}
	sb.WriteString("\n按位置: ")
	fmt.Fprintf(&sb, "head %.1f%% | mid %.1f%% | tail %.1f%%\n",
		m.ByZone[ZoneHead].Pct, m.ByZone[ZoneMid].Pct, m.ByZone[ZoneTail].Pct)
	if m.MidHeavy {
		fmt.Fprintf(&sb, "⚠ 中段承载 %.1f%% token（阈值 %.0f%%），U 型衰减风险\n",
			m.MidPct, MidHeavyThreshold*100)
	}
	return sb.String()
}
