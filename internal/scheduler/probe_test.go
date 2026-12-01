package scheduler

import (
	"testing"

	"yg-gateway/internal/metrics"
)

// TestProbeLedgerRecordsCheckin F5：签到成功与失败都记账（失败同样有成本），
// 且成本列保持 unknown（不写 0）。
//
// 牙齿：把失败路径的 s.probe 去掉 → 第二次断言 attempts 停在 1、failures 停 0 而 FAIL。
func TestProbeLedgerRecordsCheckin(t *testing.T) {
	schedulerFastDelays(t)
	withGlobalSwitch(t)
	stub, s := schedulerNewCoverStub(t, schedulerCoverAuth("u1"), globalAccount(t, "u-gl"))
	led := metrics.NewProbeLedger()
	s.SetProbeSink(led)

	s.RunCheckinNow()

	// F5b 后签到末尾会连带跑 growth（streak），行数不再只有 1，故按 key 取行；
	// 真正的不变量是「global 号不产生任何探测」。
	rowOf := func(rows []metrics.ProbeRow, kind, lane string) *metrics.ProbeRow {
		for i := range rows {
			if rows[i].Kind == kind && rows[i].Lane == lane {
				return &rows[i]
			}
		}
		return nil
	}
	rows := led.Snapshot()
	for _, r := range rows {
		if r.Lane == "global" {
			t.Fatalf("global 号不该产生探测：%+v", r)
		}
	}
	r := rowOf(rows, "checkin", "cn")
	if r == nil {
		t.Fatalf("缺 checkin/cn 行：%+v", rows)
	}
	if r.Stat.Attempts != 1 || r.Stat.Failures != 0 {
		t.Errorf("成功一次后 attempts/failures = %d/%d want 1/0", r.Stat.Attempts, r.Stat.Failures)
	}
	if r.Stat.CostKnown() {
		t.Errorf("成本应保持 unknown（无样本），实际 %+v", r.Stat)
	}

	// 失败也要记账：上游返回业务错误码 11140 → DailyCheckin 为 err。
	stub.checkinBody = `{"code":11140,"msg":"request illegal"}`
	s.RunCheckinNow()

	r = rowOf(led.Snapshot(), "checkin", "cn")
	if r == nil {
		t.Fatal("失败后 checkin/cn 行消失")
	}
	if got := r.Stat.Attempts; got != 2 {
		t.Errorf("失败后 attempts = %d want 2（失败也必须记一笔）", got)
	}
	if got := r.Stat.Failures; got != 1 {
		t.Errorf("失败后 failures = %d want 1", got)
	}
}

// TestProbeLedgerRecordsTravelAndGrowth F5b：travel 与 growth 两族的探测也进了账本，
// 且都被记到 cn 通道（global/enterprise 号在这两族本就被门控跳过）。
func TestProbeLedgerRecordsTravelAndGrowth(t *testing.T) {
	schedulerFastDelays(t)
	stub, s := schedulerNewCoverStub(t, schedulerCoverAuth("u1"))
	led := metrics.NewProbeLedger()
	s.SetProbeSink(led)

	s.RunCheckinNow()

	rows := led.Snapshot()
	has := map[string]bool{}
	for _, r := range rows {
		has[r.Kind] = true
	}
	if !has["growth"] {
		t.Errorf("growth 族未记账：%+v", rows)
	}
	if !has["checkin"] {
		t.Errorf("checkin 族未记账：%+v", rows)
	}
	if got := stub.hits("/activity/travel"); got > 0 && !has["travel"] {
		t.Errorf("travel 打了上游却没记账（hits=%d）", got)
	}
}

// TestProbeLedgerNotWiredIsNoop 未注入账本时调度行为与既有完全一致（零回归）。
func TestProbeLedgerNotWiredIsNoop(t *testing.T) {
	schedulerFastDelays(t)
	stub, s := schedulerNewCoverStub(t, schedulerCoverAuth("u1"))
	s.RunCheckinNow()
	if got := stub.hits("/daily-checkin"); got != 1 {
		t.Errorf("签到调用 = %d want 1（未注入账本不得影响调度）", got)
	}
	if s.ProbeSink() != nil {
		t.Errorf("未注入时 ProbeSink 应为 nil")
	}
}
