# feat-provider-failure-matrix — F15 判定矩阵（第一刀）

- 日期：2026-12-05
- 类型：行为变更（非 codebuddy 出站失败处置）
- 关联：`docs/plans/2026-12-05-breadth-execution-design.md` §3

## 改了什么

1. `internal/server/providerfail.go`（新）— 判定矩阵：
   `429 → rate_limit`（不罚账号，窗口 = `Retry-After`，缺省 6h）、
   `404 / "Model is unavailable" → model_gone`（不罚）、
   `401/403 → credential`（罚）、`5xx → transient`（罚）、其余 4xx → `client`（不罚）。
   外加 `noteProviderFailure` 作为"罚不罚"的唯一入口。
2. `internal/server/handler_provider.go` — 出站失败时把判定写进 `run.lastProviderFail`，
   并从响应头解析 `Retry-After`（复用 `upstream.ParseRetryAfter`，没有新解析代码）。
3. `internal/server/chatrun.go` — 把原来的无条件 `Pool.NoteError(acct.UID)` 换成
   `h.noteProviderFailure`，429/404/4xx 不再喂熔断计数。

## 为什么

旁挂 provider 的 429 是**出口 IP 的免费额度窗**，不是账号坏了。记到账号上会导致
换 key 无效、换号无效，还把健康号推进熔断——这正是十渠道接入后最先会踩的坑。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 新增用例 | `go test ./internal/server -run 'ProviderFail\|NoteProviderFailure\|ServeProviderCompatCaptures'` | ok |
| **牙齿**（把 429 改回"罚账号"） | 同上 | FAIL ×3：`penalizesAccount=true，want false`、`429 被记为账号失败` |
| 整包回归 | `go test ./internal/server -count=1` | ok（13.0s） |
| 格式/静态 | `gofmt -l ./internal/server`、`go vet ./internal/server` | 均无输出 |
| 依赖方向 | `scripts/check-boundaries.ps1` | 通过 |
| 体量棘轮 | `scripts/check-depth.ps1` | 未回退 |

## 明确没做（留给下一刀）

- **窗口没有接进路由**：现在只是"算出了 window 并写日志"，同一 provider 的下一个请求
  仍会再撞一次墙。要让"窗口内本地拒绝、0 出站"生效，需要 provider 级健康状态机（F8）。
- **没有 metric**：`ErrKinds` 只统计 codebuddy 分类，provider 判定目前只有日志。
  下一刀接 `/metrics` 时一起补（`yg_provider_verdict_total{verdict}`）。
- 没有改 `fallback` 路径（`handler_fallback.go` 的失败处置仍按原样）。

## 怎么回滚

`git revert` 本变更即可；无配置变更、无数据迁移、不影响 `/v1/models` 与 `D:\yg-gateway` 现有配置。
