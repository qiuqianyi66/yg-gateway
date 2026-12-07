# feat-provider-health-gate — F8 provider / fallback 通道级健康闸

- 日期：2026-12-07
- 类型：行为变更（出站前本地拒绝；仅影响非 codebuddy provider 与 fallback）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F8、F15（`feat-provider-failure-matrix`）

## 改了什么

1. `internal/server/providerhealth.go`（新）— `providerGate`：按 provider / fallback 端点
   记连败与冷却窗。
   - `pfRateLimit`：窗口 = `Retry-After`（缺省 6h），窗口内本地拒绝、0 出站；
   - `pfTransient` / `pfCredential`：连 3 次进 5min 冷却；到期 half-open **只放 1 次**，
     试探成功复位，试探失败直接重新冷却（不给第二次机会）；
   - `pfModelGone` / `pfClient`：provider 本身是活的，不动闸门。
2. `internal/server/chatrun.go` — provider 分支出站前过闸：冷却期内直接 `fail` 释放租约并
   换号；429 窗口回 429 语义（`Retry-After`=剩余）、5xx 熔断回 503，都写进 `run.lastErr`
   供末端透传。失败时把 F15 判定喂给闸门。
3. `internal/server/handler_provider.go` — 成功收尾复位闸门（`noteProviderSuccess`）。
4. `internal/server/handler_fallback.go` — fallback 端点进级联前过闸；连接/读流失败记
   transient，成功转发复位。冷却中的端点直接跳过，级联语义不变。

## 为什么

F15 只算出窗口，没有消费方——同一 provider 的下一个请求照样出站，继续撞墙并烧账号
失败计数。F8 补上消费方，把"窗口内本地拒绝"落成事实。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 新增用例 | `go test ./internal/server -run 'TestProviderGate\|TestFallbackSkips'` | ok |
| **牙齿**（allow 恒放行） | 同上 | FAIL ×5（熔断/半开/试探重冷/429 窗/fallback 跳过） |
| fallback 0 出站 | `TestFallbackSkipsCooledEndpoint` | 冷却期 hits=0；复位后 hits=1 |
| 整包 + 全量门禁 | `scripts/pre-commit.ps1` | 见提交前输出 |

## 明确没做

- **没有 metric**：只有 `INFO: [provider] 本地拒绝 ...` 与 `[fallback] 跳过` 日志。
- **provider rotate 无独立端到端用例**：需要完整选号链（池+端点+模型白名单），
  本次用闸门单测 + fallback 端到端覆盖；provider 分支接线靠编译与代码评审。
- 冷却时长固定（5min），未做指数退避/可配置。

## 怎么回滚

`git revert` 本提交；状态纯内存，无配置、无数据迁移，重启即清零。
