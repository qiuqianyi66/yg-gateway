# 401-refresh-failfast 变更记录

> 目录：`.harness/changes/401-refresh-failfast/`
> 需求：`docs/prd/REQ-yg-gateway-401-refresh-failfast-2026-12-11.md`
> 无数据库迁移（状态仍落 `data/state.json`）。

## 一、变更概览

| 项 | 内容 |
|---|---|
| 功能名 | 401 无业务信封：强制 refresh → 失败/仍 401 即禁用止损 |
| 类型 | fix + test（L2 业务逻辑） |
| 涉及范围 | `internal/server/chatrun.go`、`internal/server/handler.go`、`internal/server/handler_test.go`；收尾含 `scripts/deploy-prod.ps1` 冒烟选型 |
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
| `TestChat401HTMLNoRefreshTokenDisables` | chat 1 次、refresh 0 次、503、账号禁用 |
| `TestChat401HTMLRefreshTransientFailureNotDisabled` | refresh 5xx：chat 1、refresh 1、503、账号不禁用 |
| `TestChat401HTMLSaveAtomicFailureStillRetries` | 落盘失败仍用内存新 token 重试，200 |
| `TestChat401HTMLPersistsAfterRefreshDisables` | chat 2 次、refresh 1 次、503、账号禁用 |
| `TestChat401HTMLTwoDeadAccountsNoStorm` | 两个死号各 chat 1 次 + refresh 1 次，共 2/2，两号都禁用（直接锁死 40 次风暴） |
| `TestChatSessionDeadDisables`（既有） | 401 带 12153 JSON 仍禁用，行为不回归 |

门禁：`go test ./...`、`go vet ./...`、`gofmt -l ./cmd ./internal`、
`check-boundaries.ps1`、`check-depth.ps1`、`pre-commit.ps1`（结果见提交记录）。

生产验证：部署后 `/status` 三号健康；cn/global 各一次 200；stderr 无新增 401 风暴/11140。

## 四、回滚

`git revert <commit>` → 重新构建 → `scripts/deploy-prod.ps1 -Exe <exe>`。
无配置/状态迁移；旧版二进制保留在 `D:\yg-gateway\backups`。

## 五、验证结果（2026-12-11）

| 项 | 结果 |
|---|---|
| 提交 | `f4bf464 fix(server): 401 无信封先强制 refresh，失败或仍 401 立即禁用止损` |
| 新 exe | SHA256 `CBC6576A762DE7E0327F1336BAAF0DE2B7417BFEFF4339150E451CEC2AE82C93`（11,889,152 B） |
| 部署 | `deploy-prod-20261211-124816.json`：health 3/3，冒烟 3/3，退出码 0 |
| cn 实测 | `cn:deepseek-v4.1-flash` → HTTP 200（231 tokens） |
| global 实测 | `global:gpt-5.6-luna` → HTTP 200（243 tokens） |
| 池状态 | total 3 / healthy 3 / cooling 0 / disabled 0；cn 1/1、global 2/2 |
| 配置 | `upstream.user_agent=""`；`client_version=5.7.7`、`cli_version=2.137.1`；global 默认 UA 平台段为 `WorkBuddy AI` |
| 已知无关失败 | `cn:hy4-preview-f` 仍 11102（上游目录无此模型）；首次部署默认冒烟恰好选中它 → 退出码 3，改用 `cn:deepseek-v4.1-flash` 重跑后退出码 0 |

401 风暴本身未在生产复现（需死 token 才会触发），由 7 个单元测试覆盖：
刷新成功重试、刷新 12153、无 refreshToken、刷新 5xx 不禁用、SaveAtomic 失败仍重试、
刷新后仍 401 禁用、双死号不形成风暴。

## 六、收尾打磨（2026-12-11）

1. **补双死号回归用例**：`TestChat401HTMLTwoDeadAccountsNoStorm` 把 11:41 的
   40 次风暴压成可断言上限（每号 1 chat + 1 refresh），防止后续改轮转时回退。
2. **部署脚本默认冒烟选型**：`scripts/deploy-prod.ps1` 不再盲取 `/v1/models`
   第一个（目录首位是 11102 的 `cn:hy4-preview-f`，首轮部署因此假红 exit 3），
   改为优先 `cn:deepseek-v4.1-flash` → `cn:hy4flash-free` → global 同类 →
   `cn:glm-5.3` → `global:gpt-5.6-luna`，都不在目录才回落第一个。
   排练 `deploy-prod.rehearsal.ps1` 59 项断言全过（不碰生产）。
3. **门禁**：干净 worktree 上 `check-depth.ps1` 通过（最大文件 801 行、
   >120 行函数 0、server/upstream 覆盖率未回退）；定向 `go test -run TestChat401HTML` 通过。
   当前主工作区的 `check-depth` 红来自未提交的 F17/F1-F4 文件，不是本次改动。
