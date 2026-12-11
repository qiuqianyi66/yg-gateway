# REQ-yg-gateway-401-refresh-failfast-2026-12-11

## 背景

2026-12-10 22:00，上游 idsvc 以 `12153: refresh token revoked` 吊销了两个 cn 账号的会话。
2026-12-11 11:41–11:42，两个已死 token 被同一批请求连续重试 **40 次上游 401**（stderr 40 条
`chat_stream ... upstream 401`，每 5 秒轮换两号），直到人工重登/移除账号才停止。

根因：401 且响应为 edge/openresty HTML（无 `code/msg` 业务信封）时，`Classify` 只能归
`ErrClient`；`applyErrorPolicy` 的 default 分支仅 `NoteFailures`，不熔断、不禁用、不 fail-fast，
轮转循环继续用同一死 token 重试。这会放大上游风控面，也让日志无法定位。

## 目标

- 401 无业务信封时，先对当前账号**强制 refresh 一次**；refresh 成功则允许同账号重试一次。
- refresh 失败且判定会话死亡（无 refreshToken / 12153 `ErrSessionDead`）→ **禁用该账号**。
- refresh 成功但重试仍 401 → **禁用该账号**，每账号最多 2 次 chat 尝试。
- 不改变 401 带业务信封（12153 JSON）的既有 `ErrSessionDead` 禁用路径。

## 验收标准（Given-When-Then）

- **G1** Given 账号 access token 已失效、refresh token 仍有效；When chat 返回 401 HTML；
  Then 网关调用 refresh 1 次，用新 token 重试 1 次并成功，账号不被禁用。
- **G2** Given chat 返回 401 HTML；When refresh 返回 12153 / 无 refreshToken；
  Then 网关只打 1 次 chat、1 次 refresh，禁用该账号，最终按池状态返回 503。
- **G3** Given chat 返回 401 HTML；When refresh 成功但新 token 再返回 401 HTML；
  Then 网关只打 2 次 chat、1 次 refresh，禁用该账号，不形成重试风暴。
- **G4** Given 两个账号的 token 都已被吊销；When 同一请求轮转；
  Then 每个账号最多 2 次 chat 尝试，不再出现 40 次连续 401。
- **G5** Given 401 带 `{"code":12153}` 业务信封；When 请求到达；
  Then 沿用既有 `ErrSessionDead` 路径禁用，不额外 refresh（避免对确定死亡会话多打一次网络）。

## 必要性

- **不修的代价已实测**：同一请求对两个死 token 连打 40 次上游 401，既放大风控面，也让
  日志被 401 淹没、无法判断是账号问题还是网关问题。
- **为什么是 refresh 而不是直接禁用**：access token 被提前吊销时 refresh token 仍可能有效
  （12/11 重登前的两个号就是 refresh 已死，但其他场景可能只是 access 过期）；先刷一次
  能救回可恢复的会话，避免把健康号误禁用。
- **为什么刷新失败要禁用**：12153 `refresh token revoked` 是会话级确定死亡，继续换号/
  重试只会重复打同一个死 token；禁用后面板可人工重登恢复。
- **为什么不加全局开关/新配置**：行为只对「401 且无业务信封」收窄，默认路径零变化；
  新增配置会增加运维面，收益不足。

## 非目标

- 不改 `MaxRotate`、冷却/熔断参数、账号选择顺序。
- 不自动重新登录（OAuth 需要用户交互）。
- 不处理 403 `11140 request illegal`（已有 Disable 分支，属风控封禁语义）。
- 不改变 R8 报文内容（conversationId / UA / 哨兵）。

## 回滚

单 commit 回滚：`git revert <commit>` 后重新构建部署。无配置迁移、无状态格式变更。
