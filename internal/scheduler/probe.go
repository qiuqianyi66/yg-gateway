// probe.go 探测账本接入（F5）：把每次自动任务打上游的动作记一笔。
//
// 为什么用接口而不是直接依赖 internal/metrics：依赖方向必须向内流动
// （AGENTS.md「依赖方向」），调度器不该为了一条观测引入新边；账本实现放在
// metrics 包，由装配层（cmd/server）注入，scheduler 只知道「有个地方能收账」。
//
// 记账口径（四态）：
//   - attempts / failures / latency = observation；
//   - credits_delta = **unknown**：一次探测花掉多少额度，只有厂商账单或探测前后
//     余额差能消解，调度器手上没有这两个数，故一律传 nil（账本整条省略，不写 0）。
package scheduler

import (
	"time"

	"yg-gateway/internal/auth"
)

// ProbeSink 探测账本的接收端（*metrics.ProbeLedger 满足该接口）。
//
// credits 为 nil 表示「成本未知」——禁止传 0 顶替（四态纪律：unknown ≠ 0）。
type ProbeSink interface {
	Record(kind, lane string, d time.Duration, ok bool, credits *int64)
}

// SetProbeSink 注入探测账本；nil = 不记账（旧装配与单测默认，行为逐位不变）。
func (s *Scheduler) SetProbeSink(sink ProbeSink) { s.probes = sink }

// ProbeSink 返回当前账本（供装配层核对；nil = 未注入）。
func (s *Scheduler) ProbeSink() ProbeSink { return s.probes }

// probeLane 账本的「通道」维度＝账号所属 realm（cn / global / enterprise）：
// 同一任务族在不同通道上的失败率与耗时是不同的问题（global 10001、企业 403 就是例子）。
func probeLane(a *auth.Auth) string {
	switch {
	case a == nil:
		return "(none)"
	case a.IsGlobal():
		return "global"
	case a.IsEnterprise():
		return "enterprise"
	default:
		return "cn"
	}
}

// probe 记一笔探测。s.probes 为 nil 时是纯 no-op（零回归：旧装配不产生任何变化）。
// R10：credits 一律 nil 是**有意的未知**，不是漏传——理由见文件头。
func (s *Scheduler) probe(kind string, a *auth.Auth, start time.Time, ok bool) {
	if s.probes == nil {
		return
	}
	s.probes.Record(kind, probeLane(a), time.Since(start), ok, nil)
}

// probeDo 包住一次上游调用并记账，返回原错误（调用方语义逐位不变）。
// 用闭包而不是在每个任务族里各写三行：调度器主文件已压在体量棘轮线上（check-depth
// maxFileLines），记账的样板代码集中在这里，避免把深度指标推高。
func (s *Scheduler) probeDo(kind string, a *auth.Auth, call func() error) error {
	start := time.Now()
	err := call()
	s.probe(kind, a, start, err == nil)
	return err
}

// probeVal 同 probeDo，但上游调用带返回值（travel/growth 多为查询型调用）。
// 类型参数由闭包签名推出，调用点写一次类型即可；没有 return 值就把 err 直接透传，
// 调用方原有的「失败记日志继续」语义逐位不变。
func probeVal[T any](s *Scheduler, kind string, a *auth.Auth, call func() (T, error)) (T, error) {
	start := time.Now()
	v, err := call()
	s.probe(kind, a, start, err == nil)
	return v, err
}
