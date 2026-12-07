// toolcompact.go 出站前工具结果压缩（F14「白嫖省积分」第一刀）。
//
// 背景：coding agent（Cline / DSH / Claude Code 一类）每轮都会把工具输出原样塞回
// 上下文——一次 40KB 的 `git diff`／日志／网页抓取，后续每个回合都要重新计费。
// 上游按 prompt token 扣积分，而中段绝大部分字节对「下一步动作」没有信息量。
//
// 做法：只动 role=tool/function 的大内容，头 4KB + 尾 2KB 原样保留，中段替换成
// 一行占位（原始字节数 + sha256 前 8），让模型知道"这里被截了、原文可用哈希定位"。
// 保守放行：小于 8KB / 看起来是报错 / 已压缩过 / 压后反而变大 → 原样不动。
//
// 为什么选头+尾：工具的结论通常在输出末尾（diff 的 hunk 尾部、命令退出状态、
// 日志最后几行），开头通常是命令回显/JSON 包装；中段是大头且最可丢。
//
// 只做文本；数组 content 只压 type=text 的分片。图片/文件 part 不碰。
// 关闭时（features.compact_tool_results=false，默认）本文件不参与任何路径。
package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// toolCompactMinBytes 小于该值的工具结果不动：压缩收益抵不过丢信息的风险。
	toolCompactMinBytes = 8 << 10
	// toolCompactHeadBytes / toolCompactTailBytes 保留的头尾字节数。
	toolCompactHeadBytes = 4 << 10
	toolCompactTailBytes = 2 << 10
	// toolCompactMarker 占位行前缀；也是幂等标记（已含即跳过，重复压缩无意义）。
	// 刻意不用尖括号：json.Marshal 会把 < > 转义成 \u003c/\u003e，占位行在 wire 上
	// 就不可读了（测试与排障都难对照）。
	toolCompactMarker = "[[yg-compact"
)

// compactToolResults 压缩 chat 请求体里 role=tool/function 的大内容。
//
// 返回 (新 body, 压缩的分片数, 省下的字节数)。没有可压缩内容或压后不变小 → 原 body。
// JSON 解析失败/没有 messages → 原 body（宁可少省，不可改坏请求）。
func compactToolResults(body []byte) ([]byte, int, int) {
	if len(body) == 0 {
		return body, 0, 0
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber() // 保留数字字面量，避免 max_tokens 之类被改写科学计数法
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return body, 0, 0
	}
	msgs, ok := root["messages"].([]any)
	if !ok {
		return body, 0, 0
	}
	parts, saved := 0, 0
	for _, raw := range msgs {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role != "tool" && role != "function" {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			if out, ok := compactToolText(c); ok {
				msg["content"] = out
				parts++
				saved += len(c) - len(out)
			}
		case []any:
			for _, p := range c {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := pm["type"].(string); t != "text" {
					continue
				}
				txt, ok := pm["text"].(string)
				if !ok {
					continue
				}
				if out, ok := compactToolText(txt); ok {
					pm["text"] = out
					parts++
					saved += len(txt) - len(out)
				}
			}
		}
	}
	if parts == 0 {
		return body, 0, 0
	}
	out, err := json.Marshal(root)
	if err != nil || len(out) >= len(body) {
		// 序列化失败或整体没变小（map 重排/转义可能撑大）→ 放弃，保持原 body。
		return body, 0, 0
	}
	return out, parts, len(body) - len(out)
}

// compactToolText 压缩单段工具文本；返回是否真的压缩。
func compactToolText(s string) (string, bool) {
	if len(s) < toolCompactMinBytes {
		return s, false
	}
	if strings.Contains(s, toolCompactMarker) {
		return s, false // 幂等：已压缩过的（例如降级重写后二次经过）
	}
	if looksLikeToolError(s) {
		return s, false // 报错全文保留：栈/exit code/错误链的定位价值最高
	}
	headEnd := runeHeadEnd(s, toolCompactHeadBytes)
	tailStart := runeTailStart(s, len(s)-toolCompactTailBytes)
	if headEnd >= tailStart {
		return s, false
	}
	sum := sha256.Sum256([]byte(s))
	out := s[:headEnd] +
		fmt.Sprintf("\n%s original_bytes=%d omitted_bytes=%d sha256=%s]]\n",
			toolCompactMarker, len(s), tailStart-headEnd, hex.EncodeToString(sum[:4])) +
		s[tailStart:]
	if len(out) >= len(s) {
		return s, false
	}
	return out, true
}

// looksLikeToolError 只嗅前 512 字节：报错通常出现在头部（exit status / traceback /
// {"error": ...}）。启发式故意保守——宁可漏压，不可把错误链截掉。
func looksLikeToolError(s string) bool {
	head := s
	if len(head) > 512 {
		head = head[:512]
	}
	h := strings.ToLower(strings.TrimSpace(head))
	for _, p := range []string{"error", "traceback", "panic:", "exception"} {
		if strings.HasPrefix(h, p) {
			return true
		}
	}
	return strings.Contains(h, `"error":`)
}

// runeHeadEnd 把头部切点回退到最近一个 UTF-8 字符起点，避免切出半个汉字。
func runeHeadEnd(s string, to int) int {
	if to >= len(s) {
		return len(s)
	}
	for to > 0 && !utf8.RuneStart(s[to]) {
		to--
	}
	return to
}

// runeTailStart 把尾部切点前进到最近一个 UTF-8 字符起点。
func runeTailStart(s string, from int) int {
	if from <= 0 {
		return 0
	}
	for from < len(s) && !utf8.RuneStart(s[from]) {
		from++
	}
	return from
}
