# feat-tool-result-compact — F14 出站前工具结果压缩（第一刀）

- 日期：2026-12-07
- 类型：行为变更（出站请求体改写，默认关闭）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F14、`docs/plans/2026-12-05-breadth-round2.md` §3.5

## 改了什么

1. `internal/server/toolcompact.go`（新）— `compactToolResults`：只压 `role=tool/function`
   的大内容，头 4KB + 尾 2KB 原样保留，中段换成
   `[[yg-compact original_bytes=N omitted_bytes=M sha256=xxxxxxxx]]` 占位行。
   放行条件：<8KB、看着像报错（`"error":` / error / traceback / panic: / exception 开头）、
   已含占位标记（幂等）、压后不变小、JSON 非法。
   UTF-8 切点回退/前进到字符边界（中文内容不会被切出半个汉字）。
2. `internal/server/chatrun.go` — `chatRun.outboundBody()`：按 `bodyGen` 缓存压缩结果，
   一次请求至多压一次；降级提示词重写 body 时 `bodyGen++` 缓存失效。
   三个出站口统一改走它：codebuddy（`ChatStreamContext`）、provider（`compat.Do`）、
   fallback（`fallbackForward`）。
3. `cmd/server/config.go` / `config_defaults.go` / `main_http_runtime.go` —
   `features.compact_tool_results`（默认 **false**）+ `WB2A_COMPACT_TOOL_RESULTS` 环境变量；
   装配期字段，改后需重载配置并重建 handler / 重启才生效。

## 为什么

coding agent 每轮把 40KB 级工具输出原样回灌上下文，上游按 prompt token 扣积分；
中段字节对下一步动作几乎无信息量。压缩后同一会话后续回合持续省费，且模型仍能看到
头尾结论 + "原文有多长、哈希是多少"的线索。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 新增用例 | `go test ./internal/server -run 'TestCompact\|TestOutboundBody'` | ok |
| 40KB→≤16KB 且省 ≥60% | 同上（`TestCompactToolResults`） | 41,033B → 6,312B（省 84.6%） |
| **牙齿**（临时禁用压缩） | 同上 | FAIL ×5，恢复后全绿 |
| 中文边界 | `TestCompactToolTextRuneBoundary` | 输出 `utf8.Valid` |
| 幂等 | `TestCompactToolResultsIdempotent` | 二次压缩原样返回 |
| 整包回归 + 全量门禁 | `scripts/pre-commit.ps1` | 见提交前输出 |

## 明确没做（留给下一刀）

- **没有 metric**：只有 `INFO: [compact] ... parts/saved` 日志；要进 `/metrics` 需下一个观测口径。
- **没有动 system / tool 定义 / 图片 part**：只压 tool 结果文本。
- **默认关闭**：生产要等 `features.compact_tool_results=true` 灰度（建议先开在 DSH 会话上观察一轮）。
- 未做"按模型上下文窗口自适应阈值"（当前固定 8KB/4KB/2KB，够用优先）。

## 怎么回滚

配置项删掉或置 `false` 即回到原行为（无需回滚代码）；彻底回滚用 `git revert` 本提交。
无数据迁移、不影响 `/v1/models` 与现有账号池。
