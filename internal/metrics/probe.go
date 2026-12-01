// probe.go 探测成本账本（F5）：按「任务族 × 通道」聚合每一次自动任务的探测。
//
// 为什么需要它：养号任务本身会打上游（签到/活跃上报/夜猫子对话/保活），其中夜猫子
// 是**真实模型对话**——探测本身烧额度。没有这本账，就分不清「额度是任务烧掉的」还是
// 「账号被限流了」，G1/G3 的成本口径无从谈起（issue 实证：OFM #708 / 9router #5149）。
//
// 四态纪律（本包最容易踩的一条）：
//   - attempts / failures / latency 是 **observation**，直接观测；
//   - **credits_delta 是 unknown**——本次探测花掉多少 credits，只有「厂商账单」或
//     「探测前后余额差」才能消解，而余额只在签到/余额刷新时才重新读。
//     所以账本**不提供** 0 值：没有样本就整条省略（写 0 会被下游读成「免费」）。
//
// 并发：任务族之间并行（runBatch 每族一个 goroutine），故一把互斥锁；
// 探测频率是「每账号每任务一次」，分钟级，锁竞争可忽略。
package metrics

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// ProbeStat 一个 (任务族, 通道) 的累计账。
type ProbeStat struct {
	Attempts     int64 `json:"attempts"`
	Failures     int64 `json:"failures"`
	SumLatencyMs int64 `json:"sum_latency_ms"`
	// 成本：未知即 0 样本（**不是** 0 成本）。见文件头四态说明。
	CreditsSamples int64 `json:"credits_samples"`
	CreditsSum     int64 `json:"credits_sum"`
}

// CostKnown 是否观测到过成本（样本数 > 0 才算）。
func (s ProbeStat) CostKnown() bool { return s.CreditsSamples > 0 }

// MeanLatencyMs 平均耗时；无样本返回 0（调用方须先看 Attempts）。
func (s ProbeStat) MeanLatencyMs() float64 {
	if s.Attempts == 0 {
		return 0
	}
	return float64(s.SumLatencyMs) / float64(s.Attempts)
}

// ProbeRow 快照中的一行（带维度，便于稳定排序与序列化）。
type ProbeRow struct {
	Kind string    `json:"kind"`
	Lane string    `json:"lane"`
	Stat ProbeStat `json:"stat"`
}

type probeKey struct{ kind, lane string }

// ProbeLedger 探测账本。零值不可用，须 NewProbeLedger；nil 安全（所有方法 nil-receiver 返回零值）。
type ProbeLedger struct {
	mu      sync.Mutex
	m       map[probeKey]*ProbeStat
	maxKeys int
}

// defaultMaxProbeKeys 维度上限：任务族 ≤ 8、通道 ≤ 4，正常远低于此。
// 设上界是为防御「伪造 lane / 未登记 kind」导致的无界增长（与 Registry.byModel 同原则）。
const defaultMaxProbeKeys = 128

// NewProbeLedger 构造账本。
func NewProbeLedger() *ProbeLedger {
	return &ProbeLedger{m: map[probeKey]*ProbeStat{}, maxKeys: defaultMaxProbeKeys}
}

// Record 记一次探测。credits 为 nil 表示成本未知（不记样本，**不写 0**）。
// ok=false 同样记账——失败也有成本，这正是本账本存在的理由。
func (l *ProbeLedger) Record(kind, lane string, d time.Duration, ok bool, credits *int64) {
	if l == nil {
		return
	}
	if kind == "" {
		kind = "(none)"
	}
	if lane == "" {
		lane = "(none)"
	}
	if d < 0 {
		d = 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := probeKey{kind: kind, lane: lane}
	st, hit := l.m[k]
	if !hit {
		if len(l.m) >= l.maxKeys {
			return // 超上界：丢弃该维度（内存不随输入无界增长）
		}
		st = &ProbeStat{}
		l.m[k] = st
	}
	st.Attempts++
	if !ok {
		st.Failures++
	}
	st.SumLatencyMs += d.Milliseconds()
	if credits != nil {
		st.CreditsSamples++
		st.CreditsSum += *credits
	}
}

// Snapshot 返回按 (kind, lane) 排序的全量快照。
func (l *ProbeLedger) Snapshot() []ProbeRow {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	rows := make([]ProbeRow, 0, len(l.m))
	for k, st := range l.m {
		rows = append(rows, ProbeRow{Kind: k.kind, Lane: k.lane, Stat: *st})
	}
	l.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return rows[i].Lane < rows[j].Lane
	})
	return rows
}

// ProbeLedger 把账本写成 Prometheus 文本（前缀由调用方给，如 "yg_gateway_"）。
//
// 成本两列只在**有样本**时输出：没有样本 = 未知，宁缺不写 0（Prometheus 里
// 缺序列比 0 值诚实——0 会被 rate()/sum() 当成真值参与聚合）。
func (p *Prometheus) ProbeLedger(prefix string, l *ProbeLedger) *Prometheus {
	rows := l.Snapshot()
	if len(rows) == 0 {
		return p
	}
	p.Help(prefix+"probe_attempts_total", "Scheduled task probes by task family and lane (realm).").
		Type(prefix+"probe_attempts_total", "counter")
	p.Help(prefix+"probe_failures_total", "Failed scheduled task probes (failures still cost quota).").
		Type(prefix+"probe_failures_total", "counter")
	p.Help(prefix+"probe_latency_ms_total", "Cumulative probe latency by task family and lane.").
		Type(prefix+"probe_latency_ms_total", "counter")
	var costRows []ProbeRow
	for _, r := range rows {
		labels := []string{`kind="` + probeEscape(r.Kind) + `"`, `lane="` + probeEscape(r.Lane) + `"`}
		p.Counter(prefix+"probe_attempts_total", r.Stat.Attempts, labels...)
		p.Counter(prefix+"probe_failures_total", r.Stat.Failures, labels...)
		p.Counter(prefix+"probe_latency_ms_total", r.Stat.SumLatencyMs, labels...)
		if r.Stat.CostKnown() {
			costRows = append(costRows, r)
		}
	}
	if len(costRows) == 0 {
		return p // 成本全未知：整块省略，不写 0
	}
	p.Help(prefix+"probe_credits_total", "Observed credits spent by probes (absent = unknown, never zero).").
		Type(prefix+"probe_credits_total", "counter")
	for _, r := range costRows {
		p.Counter(prefix+"probe_credits_total", r.Stat.CreditsSum,
			`kind="`+probeEscape(r.Kind)+`"`, `lane="`+probeEscape(r.Lane)+`"`)
	}
	return p
}

// probeLabelEscaper 标签值转义（与 prom.go 的暴露语义一致：反斜杠、引号、换行）。
// kind/lane 来自内部常量，但仍转义——账本是对外暴露面，不假设上游输入干净。
var probeLabelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// probeEscape 转义标签值。
func probeEscape(s string) string { return probeLabelEscaper.Replace(s) }
