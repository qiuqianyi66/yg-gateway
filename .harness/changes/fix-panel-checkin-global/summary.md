# fix-panel-checkin-global

## 改了什么

- `internal/panel/panel.go`（`accountCheckin`）：在既有企业号分支后新增 `a.IsGlobal()` 分支。
  global 号点击面板「签到」时不再调 `POST /v2/billing/meter/daily-checkin`，改为返回说明
  `checkin_message`（含 "global"）+ 照常刷新余额。
- 刻意**不**补调 `GlobalCompleteRegistration` / `ClaimTrial`：登录（`login.go:269`）与导入
  （`import.go:134`）已覆盖，批量另有 `cmd/trial`；手动点一下打两次上游只会放大风控面。
- `internal/panel/coverage_handlers_test.go`：`TestPanelHandlersAccountCheckin` 增第 (6) 段
  global 用例，原 (1)–(5) CN/企业用例逐位保留。

## 为什么（证据，不是推断）

- 原计划 F6 假设"排程仍在给 global 号跑签到"——**实测不成立**：`scheduler.go:580`、`travel.go:65`、
  `streak.go:30`、`blackcat.go:43`、`taskcenter.go:111/264/572` 均已 `IsGlobal()` 跳过。
- 生产日志 13 条 `10001` 逐条看过来源：**8 条**是 uid 838f8334 / d5f22fff（credits 240 档，即
  两个 global 号）的「签到活动未开启或已过期」，全部来自 `panel: checkin`（手动按钮）；
  另 **5 条**是 cn 号「今天已签到，请明天再来」的幂等拒绝，无害。
- 故唯一漏点是面板单号签到入口对企业号有门控、对 global 没有。

## 怎么验证

- `go test ./internal/panel -run TestPanelHandlersAccountCheckin -count=1` PASS（2026-11-29）。
- **牙齿实跑**：临时改成 `else if false && a.IsGlobal()` → 该用例 FAIL
  （`global 号不该调签到端点，命中 1 次`）；改回后 PASS。
- `go test ./... -count=1` 全绿（无 FAIL/panic）；`go vet ./internal/panel ./internal/scheduler` 无输出；
  `go fmt ./internal/panel` 无改动。
- `scripts/check-boundaries.ps1` 退出 0；`scripts/check-depth.ps1` 退出 0（server 包覆盖率 83.9%→85.1%，只升不降）。

## 怎么回滚

- 删除 `panel.go` 里的 `else if a.IsGlobal() { ... }` 分支与测试第 (6) 段即可；无配置、无数据迁移、
  不触碰上游报文（R8 零改动）。

## 附带产出

- `docs/plans/2026-11-29-station-v2-gaps.md` F6 段按上述实测重写（原"跳过 activity"的前提被撤销：
  activity 对 global **保持上报**，PR #45 实测可用）。
