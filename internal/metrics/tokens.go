// tokens.go 按调用方（agent_kind）聚合的 token 账本（P0，2026-11-30）。
//
// 为什么需要：/status 的 agent_profile 是**最近窗口现算**，回答不了「命中率这两小时
// 掉了没」。Prometheus 侧此前只有 attempts/histogram，token 与缓存命中完全不可见。
//
// 四态口径（与 reqlog/profile.go 逐位一致，改这里必须同步改那里）：
//   - prompt_tokens 是上游返回值 = observation；
//   - cache_hit 独立观察，有就累加；
//   - cache_miss **未知时不累加、也不补 0**——只把 cache_miss_unknown 计数 +1，
//     否则 0 会被读成「全命中」；
//   - agent_kind 空 → "unknown" 桶（没采集），与 "other"（采到了不认识）分开。
package metrics

import (
	"sort"
	"sync"
)

// tokenMaxDims 维度上限：agent_kind 是闭词表（约 10 个），上限只为防伪造标签。
const tokenMaxDims = 64

// TokenStat 单个 agent 的累计值。
type TokenStat struct {
	Prompt      int64 `json:"prompt_tokens"`
	Hit         int64 `json:"cache_hit_tokens"`
	Miss        int64 `json:"cache_miss_tokens"`
	MissUnknown int64 `json:"cache_miss_unknown"`
	Requests    int64 `json:"requests"`
}

// TokenRow Snapshot 的一行（按 agent 名排序，输出稳定）。
type TokenRow struct {
	Agent string    `json:"agent"`
	Stat  TokenStat `json:"stat"`
}

// TokenLedger 并发安全的 token 账本。零值不可用，用 NewTokenLedger 构造。
type TokenLedger struct {
	mu   sync.Mutex
	by   map[string]*TokenStat
	dims int
}

// NewTokenLedger 建账本。
func NewTokenLedger() *TokenLedger {
	return &TokenLedger{by: map[string]*TokenStat{}}
}

// TokenUnknownAgent 未采到 agent_kind 的桶名（与 reqlog.UnknownAgentBucket 同值）。
const TokenUnknownAgent = "unknown"

// Record 记一次请求。missKnown=false 表示上游未给 miss（不得当 0 累加）。
func (l *TokenLedger) Record(agent string, prompt, hit, miss int64, missKnown bool) {
	if l == nil {
		return
	}
	if agent == "" {
		agent = TokenUnknownAgent
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.by[agent]
	if !ok {
		// 预留 1 个槽给 unknown：溢出时新 agent 并入 unknown，而不是再造第 65 个桶。
		if len(l.by) >= tokenMaxDims-1 {
			agent = TokenUnknownAgent
			s, ok = l.by[agent]
		}
		if !ok {
			s = &TokenStat{}
			l.by[agent] = s
			l.dims++
		}
	}
	s.Requests++
	s.Prompt += prompt
	s.Hit += hit
	if missKnown {
		s.Miss += miss
	} else {
		s.MissUnknown++
	}
}

// Snapshot 返回按 agent 名排序的行（调用方拿的是副本，可安全读）。
func (l *TokenLedger) Snapshot() []TokenRow {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	rows := make([]TokenRow, 0, len(l.by))
	for a, s := range l.by {
		rows = append(rows, TokenRow{Agent: a, Stat: *s})
	}
	l.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].Agent < rows[j].Agent })
	return rows
}

// TokenLedger 把账本写成 Prometheus 文本。
// 未注入（nil）时整块不出现——「没装」不能用 0 冒充。
func (p *Prometheus) TokenLedger(prefix string, l *TokenLedger) {
	if p == nil || l == nil {
		return
	}
	rows := l.Snapshot()
	if len(rows) == 0 {
		return
	}
	type series struct {
		name string
		help string
		get  func(TokenStat) int64
	}
	// 名字带 agent_ 前缀：不与既有 `tokens_total{kind="prompt|completion"}`（全局
	// usage 桶）撞名，也避免看板把两种口径混在一条曲线里。
	all := []series{
		{"agent_prompt_tokens_total", "Upstream prompt tokens by calling agent kind.", func(s TokenStat) int64 { return s.Prompt }},
		{"agent_cache_hit_tokens_total", "Prompt cache hit tokens by agent kind (observed only).", func(s TokenStat) int64 { return s.Hit }},
		{"agent_cache_miss_tokens_total", "Prompt cache miss tokens by agent kind (unknown misses excluded).", func(s TokenStat) int64 { return s.Miss }},
		{"agent_cache_miss_unknown_total", "Requests whose cache miss count was unknown (never counted as zero).", func(s TokenStat) int64 { return s.MissUnknown }},
	}
	for _, sr := range all {
		p.Help(prefix+sr.name, sr.help)
		p.Type(prefix+sr.name, "counter")
		for _, r := range rows {
			// miss 全未知的 agent 不出 miss 样本：写 0 会被 PromQL 当真值参与
			// 「命中率」分母（unknown ≠ 0）。已知 0 与未知在这里必须不同形。
			if sr.name == "agent_cache_miss_tokens_total" && r.Stat.Miss == 0 && r.Stat.MissUnknown > 0 {
				continue
			}
			p.Counter(prefix+sr.name, sr.get(r.Stat), `agent="`+probeEscape(r.Agent)+`"`)
		}
	}
}
