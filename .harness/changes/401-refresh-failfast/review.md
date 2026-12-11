# 401-refresh-failfast 评审记录

> 评审对象：`internal/server/chatrun.go` 的 `handle401` / `refreshOn401` 与
> `handleErrorPath` 的 401 分支；`internal/server/handler.go` 的 `authRetried` 初始化；
> `internal/server/handler_test.go` 的 3 个端到端用例。

## 1. 正确性

- 401 无信封只匹配 `status==401 && kind==ErrClient`；带 12153 JSON 的 401 仍走既有
  `ErrSessionDead`，不重复 refresh（G5）。
- 每账号最多 1 次 refresh；刷新成功最多 1 次重试；刷新后仍 401 直接禁用（G1–G3）。
- 两个死号同一请求最多各 2 次 chat 尝试，不再 40 次风暴（G4）。
- 刷新失败区分「会话死亡」与「网络抖动」：前者禁用，后者仅 `NoteFailures`，避免误杀。

## 2. 安全性

- 不改变 R8 报文内容；不新增出站端点；refresh 仍走既有 `RefreshTokenContext`。
- `SaveAtomic` 失败只记 ERR 并继续用内存新 token，不静默吞（R10）。
- 禁用是止损而非封号：账号仍可由面板重新登录恢复。

## 3. 性能

- 每次 401 最多多 1 次 refresh 网络调用；成功重试上限 1 次，显著低于旧逻辑的
  无限轮转（实测 40 次）。正常 200 路径零改动、零额外分配（map 仅请求级初始化）。

## 4. 兼容性

- `ErrClient` 仍保留给其他 4xx 的既有处置；只对 401 收窄语义。
- 新增 `chatRun` 字段，不影响外部 API/配置/状态格式。
- 单账号池在刷新失败时返回 503，与既有末端错误构造一致。

## 5. 可运维性

- 三条日志可区分：`forcing token refresh`、`refresh failed ... disable session`、
  `401 persisted after refresh; disable session`。
- 面板 `disabled` 状态与原因（`refresh session dead`）可查；重登后热加载恢复。

## 6. 可测试性

- 三个端到端用例覆盖成功重试、刷新失败、重试仍 401；既有
  `TestChatSessionDeadDisables` 保证 12153 JSON 路径不回归。
- 断言上游调用次数（chat/refresh），能直接抓住「重试风暴」回归。

## 结论

通过。无阻塞项；建议后续（非本次）评估把 401 刷新成功率纳入 `/status` 观测。
