# feat-probe-ledger

## 改了什么

- 新增 `internal/metrics/probe.go`：`ProbeLedger`（按「任务族 × 通道」聚合探测），
  字段 `attempts / failures / sum_latency_ms / credits_samples / credits_sum`；
  维度上限 128（防伪造标签无界增长）；`Prometheus.ProbeLedger(prefix, l)` 输出
  `probe_attempts_total` / `probe_failures_total` / `probe_latency_ms_total`。
- 新增 `internal/scheduler/probe.go`：`ProbeSink` 接口 + `SetProbeSink` + `probeDo`
  包装器 + `probeLane`（cn / global / enterprise）。**scheduler 不 import metrics**，
  依赖方向不变（装配层注入实现）。
- 记账接入 4 个真正打上游的任务族：checkin / activity / keepalive / blackcat。
- `/metrics` 新增 probe 段（`server.Config.Probes`）；装配在 `cmd/server/main.go`
  把同一个 `*metrics.ProbeLedger` 注入调度器与 handler（同源，不重复统计）。
- 结构治理：余额刷新三段（`RunBalanceRefreshNow` / `StartBalanceRefresh` /
  `SetBalanceInterval`）从 `scheduler.go` 切到新文件 `balance.go`——行为逐位不变，
  只为把 `maxFileLines` 压回棘轮线内（见下「遇到的坑」）。

## 四态口径（这条最容易做错）

- `attempts / failures / latency` = **observation**，直接观测。
- `credits_delta` = **unknown**：一次探测花掉多少额度，只有厂商账单或探测前后
  余额差能消解，调度器手上没有这两个数 → 一律传 `nil`，账本整条省略，
  **`probe_credits_total` 在没有样本时整块不输出**（写 0 会被 `rate()/sum()` 当真值）。

## 怎么验证

- `go test ./internal/metrics -run Probe -count=1` PASS（聚合/排序/空标签/nil/上限/成本未知不写 0）。
- `go test ./internal/scheduler -run Probe -count=1` PASS：checkin 成功记 1 笔、
  上游 11140 失败后 `attempts=2 / failures=1`；`uid-gl`（global）零探测；
  未注入账本时调度行为与既有逐位一致。
- **牙齿**：把失败路径的记账去掉 → 第二次断言 `attempts=2` 会停在 1 而 FAIL。
- 全量 `go test ./... -count=1` 全绿；`go vet` 无输出；`gofmt -l` 空。
- `check-boundaries.ps1` 0；`check-depth.ps1` 0（metrics 覆盖率 84.6%→86.1%、
  server 83.9%→85%）；`pre-commit.ps1 -Fast` 11/11。

## 遇到的坑（记下来，别重犯）

1. **体量棘轮会咬人**：往 `scheduler.go` 加 14 行直接触发 `REGRESSED: maxFileLines 801 → 815`。
   正确做法是按棘轮意图**拆文件**（本次切出 `balance.go`），不是 `-Update` 放宽。
2. **PowerShell 改文件会带 CRLF**：`Set-Content`/`Get-Content|Set-Content` 一轮下来
   `gofmt -l` 会把整个文件判成漂移。改写 Go 文件后必须显式落 LF
   （`[IO.File]::WriteAllText(path, text -replace "\r\n","\n")`）。

## 怎么回滚

- 删 `internal/metrics/probe.go`、`internal/scheduler/probe.go`、`balance.go` 的三个
  函数搬回 `scheduler.go`，并回退 4 处 `probeDo` 调用与 `server.Config.Probes`；
  无配置项、无数据迁移、不触碰上游报文（R8 零改动）。

## F5b 补账（2026-11-30）

- 新增 `probeVal[T]`（`probe.go`）：给带返回值的上游调用记账的泛型包装，语义与
  `probeDo` 一致；调用点写一次类型，调用方「失败记日志继续」的分支逐位不变。
- **travel 7 处**：`BuddyInfo` / `TravelStatus` / `TravelDepart` / `TravelClaim` /
  `ReportChatActivity`（领养前置）/ `BuddyAgreement` / `BuddyFirst`。
- **growth 8 处**：`ClaimGift` / `ClaimCompensation` / `GrowthStreakFull`×2 /
  `GrowthRedeemTier` / `LotteryChances` / `LotteryDraw` / `HeatmapYesterdayMissed` /
  `UseMakeupCard`。
- **snapshot 不接，且不是漏做**：`RunSnapshotNow` 只读内存 `Pool.List()` + 本地写盘，
  **零上游调用**，给它记账等于伪造探测（attempts 会凭空增长）。这条要写进
  「为什么没做」，不许在报表里出现 snapshot 行。
- 测试：`TestProbeLedgerRecordsCheckin` 改为按 `(kind,lane)` 取行（签到尾部会连带跑
  growth，行数不再恒为 1），不变量改为「**任何 lane=global 的行都不存在**」；
  新增 `TestProbeLedgerRecordsTravelAndGrowth` 断言 growth 记账、travel 打了上游就必须
  有 travel 行。
- 门禁：`go test ./...` 全绿、`go vet` 0、`gofmt -l` 空、`pre-commit -Fast` 11/11。
  一次 `check-depth` 在总闸里报红、单独重跑即通过 —— 是 `go test -cover` 并行时的
  瞬时失败（同一命令隔一分钟复跑 0），不是指标回退；已连跑两次确认。

## 未覆盖（F5b 之后仍缺的，别当成做完了）

- `credits` 维度的**真实消解条件**：需要一次「探测前后余额快照」（或厂商账单），
  否则永远 unknown（已写进计划 §unknown）。
