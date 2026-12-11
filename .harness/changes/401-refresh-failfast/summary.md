# 401-refresh-failfast 变更记录

> 目录：`.harness/changes/401-refresh-failfast/`
> 需求：`docs/prd/REQ-yg-gateway-401-refresh-failfast-2026-12-11.md`
> 无数据库迁移（状态仍落 `data/state.json`）。

## 一、变更概览

| 项 | 内容 |
|---|---|
| 功能名 | 401 无业务信封：强制 refresh → 失败/仍 401 即禁用止损 |
| 类型 | fix + test（L2 业务逻辑） |
| 涉及范围 | `internal/server/chatrun.go`、`internal/server/handler.go`、`internal/server/handler_test.go` |
| 触发证据 | 2026-12-11 11:41–11:42 两个已吊销 cn 号被连续重试 40 次上游 401 |

## 二、改了什么

### 2.1 新增 per-request 状态

`chatRun.authRetried map[string]bool`：记录本请求内哪些账号已做过「401 → 强制 refresh」，
保证每账号最多刷新一次。

### 2.2 新增 `handle401`

`handleErrorPath` 在 `status == 401 && kind == ErrClient`（无业务信封）时转交
`handle401`：

1. 首次：调 `RefreshTokenContext` 刷新一次；成功则 `SaveAtomic`（失败仅 ERR 日志）、
   `delete(tried, uid)`、释放租约、允许同账号重试一次。
2. 首次刷新失败：
   - 无 refreshToken / `ErrSessionDead`（含 12153）→ `applyErrorPolicy(ErrSessionDead)`
     禁用账号；
   - 其他（网络/5xx）→ 只 `NoteFailures`，不禁用，换号。
3. 已刷新过仍 401 → 直接 `applyErrorPolicy(ErrSessionDead)` 禁用，不再刷新/重试。

### 2.3 明确不改

- 401 带业务信封（12153 JSON）仍走既有 `ErrSessionDead` 路径，不额外 refresh。
- 403 `11140`、WAF、内容拦截、模型级错误路径不动。
- R8 报文（conversationId / UA / `chatcmpl-wb2api` 哨兵）不动。

## 三、验证

单测（`internal/server/handler_test.go`）：

| 用例 | 断言 |
|---|---|
| `TestChat401HTMLRefreshesThenRetries` | chat 2 次、refresh 1 次、200、账号未禁用、access token 已更新 |
| `TestChat401HTMLRefreshDeadDisables` | chat 1 次、refresh 1 次、503、账号禁用 |
| `TestChat401HTMLPersistsAfterRefreshDisables` | chat 2 次、refresh 1 次、503、账号禁用 |
| `TestChatSessionDeadDisables`（既有） | 401 带 12153 JSON 仍禁用，行为不回归 |

门禁：`go test ./...`、`go vet ./...`、`gofmt -l ./cmd ./internal`、
`check-boundaries.ps1`、`check-depth.ps1`、`pre-commit.ps1`（结果见提交记录）。

生产验证：部署后 `/status` 三号健康；cn/global 各一次 200；stderr 无新增 401 风暴/11140。

## 四、回滚

`git revert <commit>` → 重新构建 → `scripts/deploy-prod.ps1 -Exe <exe>`。
无配置/状态迁移；旧版二进制保留在 `D:\yg-gateway\backups`。
