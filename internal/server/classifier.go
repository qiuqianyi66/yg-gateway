// classifier.go 意图/难度分类器（蒸馏自 yetone/magpie 的
// internal/gateway/classify.go，2026-12-03 实测阅读源码后裁剪）。
//
// magpie 的原始设计（读源码得到，不是 README）：
//   - 每个用户 turn 开始时问一次分类器，答案决定 group 内哪个 member 先接；
//   - turn 内不再问（工具结果回原模型，`turnRule` 保存决定）；
//   - 相同消息 + 意图缓存 10 分钟（classifyKeep）；
//   - 失败后静默 30 秒（classifyRest），不反复花钱；
//   - 分类器调用走网关自己（"the call goes through magpie itself"），
//     复用鉴权、failover、用量统计；
//   - 回答强制是数字（"Answer with the number only"），解析简单且不易被自由文本带偏。
//
// yg-gateway 的裁剪：没有 group/member 概念，分类结果只做两件事——
//  1. 写进响应头（X-YG-Intent / X-YG-Difficulty），让人看到网关怎么理解这条请求；
//  2. auto 路由在难度 4 时升档（与长上下文规则同向）。
//
// 三条硬约束：分类器永远是免费模型；超时 2 秒；失败一律降级，绝不让分类拖慢主请求。
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"yg-gateway/internal/session"
)

const (
	// classifyTimeout 5 秒：实测 cn:hy4flash-free（only_reasoning）单次 2.6–4.2 秒——
	// 它先输出 150–250 token 的 reasoning 再给 content。2 秒会杀掉所有调用。
	classifyTimeout = 5 * time.Second
	classifyKeep    = 10 * time.Minute
	classifyRest    = 30 * time.Second
	// classifyMaxLen 只取用户消息前 2000 字节：分类不需要读完整上下文，
	// 长消息整段送给免费模型反而会撑爆它的窗口、拖慢响应。
	classifyMaxLen = 2000
	// classifyMaxTokens reasoning 模型要先思考再回答：8 个 token 会在 reasoning
	// 中途截断，content 永远为空（实测根因）。512 实测足够且免费模型零积分。
	ClassifyMaxTokens = 512
)

// ClassifierModel 分类器默认模型：必须是免费模型，分类失败不能产生费用。
const ClassifierModel = "cn:hy4flash-free"

// SelfCallConfig 分类器自调用参数（由 cmd/server 注入；nil = 分类器关闭）。
//
// 为什么是函数而不是 BaseURL + http.Client：R6 硬红线——internal/ 包不发
// 出站请求，出站集中在 internal/upstream。自调用 HTTP 放在 cmd/server
// （与 opsagent_model.go 的 gatewayRuntimeModel 同一模式），这里只接收能力。
type SelfCallConfig struct {
	// Classify 发一条分类请求，返回模型原始回答（如 "2 3"）。
	Classify func(ctx context.Context, system, user string) (string, error)
}

// Classification 一次分类结果。
type Classification struct {
	Intent     string `json:"intent"`
	Difficulty int    `json:"difficulty"`
	Source     string `json:"source"` // classify / cache / fallback / off
}

// classifyPrompt 蒸馏自 magpie 的 classifyPrompt：同为「编号类别 + 只回数字」，
// 类别换成 coding agent 的实际任务分布（magpie 的类别由 group 配置，我们内建）。
const classifyPrompt = `You sort a user's message, sent to an AI assistant, into one kind, and judge how hard it is.
Kinds:
1 code_write: write or modify code
2 code_debug: fix an error, failing test or crash
3 code_review: review, explain or refactor existing code
4 ops: operate a system - deploy, config, logs, incidents
5 writing: prose, docs, reports, translation
6 analysis: compare, statistics, data, research
7 chat: greetings, simple questions, small talk
Difficulty:
1 trivial: one-liner, no thinking
2 easy: small change, obvious path
3 medium: multi-file, needs context or tools
4 hard: architecture, subtle bug, long reasoning
Answer with the kind number and the difficulty number, like: 2 3. Answer with the two numbers only.`

var kindNames = map[int]string{
	1: "code_write",
	2: "code_debug",
	3: "code_review",
	4: "ops",
	5: "writing",
	6: "analysis",
	7: "chat",
}

type classifyEntry struct {
	cls Classification
	at  time.Time
}

var classifyCache = struct {
	sync.Mutex
	m map[string]classifyEntry
}{m: map[string]classifyEntry{}}

// classifyQuiet 失败后的静默期：整个进程共享，避免一款模型挂了之后
// 每个请求都去撞同一面墙（magpie 的 classifyRest 同语义）。
var classifyQuiet = struct {
	sync.Mutex
	until time.Time
}{}

// classify 对一条用户消息做意图/难度分类。永不 panic、永不阻塞超过 2 秒。
func (h *Handler) classify(message string) Classification {
	if h.cfg.SelfCall == nil || h.cfg.SelfCall.Classify == nil {
		return Classification{Source: "off"}
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		return Classification{Source: "fallback"}
	}
	if len(msg) > classifyMaxLen {
		msg = msg[:classifyMaxLen]
	}
	key := classifyKey(msg)

	classifyCache.Lock()
	if e, ok := classifyCache.m[key]; ok && time.Since(e.at) < classifyKeep {
		classifyCache.Unlock()
		e.cls.Source = "cache"
		return e.cls
	}
	classifyCache.Unlock()

	classifyQuiet.Lock()
	if time.Now().Before(classifyQuiet.until) {
		classifyQuiet.Unlock()
		return Classification{Source: "fallback"}
	}
	classifyQuiet.Unlock()

	cls, err := h.askClassifier(msg)
	if err != nil {
		classifyQuiet.Lock()
		classifyQuiet.until = time.Now().Add(classifyRest)
		classifyQuiet.Unlock()
		return Classification{Source: "fallback"}
	}
	cls.Source = "classify"

	classifyCache.Lock()
	classifyCache.m[key] = classifyEntry{cls: cls, at: time.Now()}
	if len(classifyCache.m) > 512 {
		cut := time.Now().Add(-classifyKeep)
		for k, e := range classifyCache.m {
			if e.at.Before(cut) {
				delete(classifyCache.m, k)
			}
		}
	}
	classifyCache.Unlock()
	return cls
}

// classifyKey s 的缓存键（sha256 前 8 字节，不存明文消息）。
func classifyKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// classifyQuick 非阻塞分类：缓存命中立即返回真值；未命中启动后台分类，
// 本次返回 pending（Source=pending），下一次同消息即命中缓存。
//
// 为什么不等：免费 reasoning 模型（cn:hy4flash-free）实测单次 2.6–5.8 秒——
// 它先吐 150–250 token 的 reasoning 再给 content。同步等待会把每个 auto 请求
// 拖慢数秒，而 auto 的价值是「选对档」，不是每条请求都必须当场分类。
func (h *Handler) classifyQuick(message string) Classification {
	if h.cfg.SelfCall == nil || h.cfg.SelfCall.Classify == nil {
		return Classification{Source: "off"}
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		return Classification{Source: "fallback"}
	}
	if len(msg) > classifyMaxLen {
		msg = msg[:classifyMaxLen]
	}
	key := classifyKey(msg)
	classifyCache.Lock()
	if e, ok := classifyCache.m[key]; ok && time.Since(e.at) < classifyKeep {
		classifyCache.Unlock()
		e.cls.Source = "cache"
		return e.cls
	}
	classifyCache.Unlock()
	h.classifyAsync(msg, key)
	return Classification{Source: "pending"}
}

// classifyInflight 同消息只允许一个后台分类在飞：一批并发请求不会把免费模型
// 打成 N 路并发（模型侧限流会连坐）。
var classifyInflight = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// classifyAsync 后台跑一次分类并写缓存。永不 panic 到调用方，永不阻塞。
func (h *Handler) classifyAsync(msg, key string) {
	classifyInflight.Lock()
	if classifyInflight.m[key] {
		classifyInflight.Unlock()
		return
	}
	classifyInflight.m[key] = true
	classifyInflight.Unlock()
	go func() {
		defer func() {
			// 分类器是旁路：任何 panic 都只影响这次分类，不碰主链路。
			recover()
			classifyInflight.Lock()
			delete(classifyInflight.m, key)
			classifyInflight.Unlock()
		}()
		classifyQuiet.Lock()
		quiet := time.Now().Before(classifyQuiet.until)
		classifyQuiet.Unlock()
		if quiet {
			return
		}
		cls, err := h.askClassifier(msg)
		if err != nil {
			classifyQuiet.Lock()
			classifyQuiet.until = time.Now().Add(classifyRest)
			classifyQuiet.Unlock()
			return
		}
		cls.Source = "classify"
		classifyCache.Lock()
		classifyCache.m[key] = classifyEntry{cls: cls, at: time.Now()}
		if len(classifyCache.m) > 512 {
			cut := time.Now().Add(-classifyKeep)
			for k, e := range classifyCache.m {
				if e.at.Before(cut) {
					delete(classifyCache.m, k)
				}
			}
		}
		classifyCache.Unlock()
	}()
}

// askClassifier 走注入的自调用能力问一次分类（实现见 cmd/server）。
// 显式指定免费模型 → 不会递归触发分类（分类只对 auto 请求生效）。
func (h *Handler) askClassifier(msg string) (Classification, error) {
	ctx, cancel := context.WithTimeout(context.Background(), classifyTimeout)
	defer cancel()
	content, err := h.cfg.SelfCall.Classify(ctx, classifyPrompt, msg)
	if err != nil {
		return Classification{}, err
	}
	return parseClassification(content)
}

// parseClassification 解析 "2 3" 形态；越界或非数字一律视为失败（走降级）。
func parseClassification(s string) (Classification, error) {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) < 2 {
		return Classification{}, fmt.Errorf("bad answer %q", s)
	}
	kind, err1 := strconv.Atoi(fields[0])
	diff, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil || kind < 1 || kind > 7 || diff < 1 || diff > 4 {
		return Classification{}, fmt.Errorf("bad answer %q", s)
	}
	return Classification{Intent: kindNames[kind], Difficulty: diff}, nil
}

// lastUserMessage 取最后一条 user 消息的纯文本 content。
// 多模态数组形态（content 是数组）返回空串——分类器不值当为此解析图片。
func lastUserMessage(view *session.RequestView) string {
	msgs := view.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(msgs[i], &m) != nil || m.Role != "user" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			return s
		}
		return ""
	}
	return ""
}
