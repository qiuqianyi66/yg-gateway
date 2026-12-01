# P0 计划：Agent 网关第一刀（2026-11-30）

## 门 1 · 需求与前提（先纠正上一版研究里的两处错误）

写 `docs/research/agent-gateway-2026-11-30.md` 时我凭印象说「没有按 agent 归因」「没有缓存命中」，
读代码后**这两条都不成立**，按证据改正：

| 上一版说法 | 实际情况（出处） |
|---|---|
| 成本归不到 agent | 已有 `agent_kind`（UA 派生，三态：空=未采 / "other" / 词表值）与 `session_fp`，`/status.agent_profile` 已按 agent 聚合 requests/tokens/cache（`internal/reqlog/profile.go`、`Event` 字段注释） |
| prompt cache 命中率不可见 | `/status` 的 `by_agent` / `top_sessions` 已有 `cache_hit_tokens` / `cache_miss_tokens`，且 miss 未知时**不累加**（`profile.go:109-112`） |
| 超窗只回 413 不给差额 | 413 message 已写「estimated prompt tokens X exceed guardrail max Y」（`guardrail.go:384-386`） |

因此 P0 收窄成**一件真正缺的事**：上面这些只在 `/status` 的最近窗口里现算，
**没有时间序列**——Prometheus 侧完全看不到 `prompt_tokens` / `cache_hit`。
`/metrics` 目前只有 attempts / histogram / kindcounters / probe（`internal/metrics/` 实测）。

## 门 2 · 范围（只做这一件）

1. 新增 `internal/metrics/tokens.go`：`TokenLedger`，按 `agent_kind` 聚合
   `prompt_tokens` / `cache_hit_tokens` / `cache_miss_tokens` / `cache_miss_unknown`（计数）。
2. `/metrics` 增加四组计数器：`prompt_tokens_total`、`cache_hit_tokens_total`、
   `cache_miss_tokens_total`、`cache_miss_unknown_total`，label 只有 `agent`（闭词表，基数可控）。
3. 装配：`server.Config.Tokens` 注入；`cmd/server` 建账本并与 `/metrics` 共用同一个实例。
4. 四态口径：miss 未知时**不加 miss 也不补 0**，只给 `cache_miss_unknown_total` +1；
   没采到 UA → `agent="unknown"`（与 profile 的桶名一致）。

**不做**：tool 级指标、能力路由、MCP、413 头（message 已有数字，先不动 wire 形状）。

## 门 3 · 验收（可判定）

- `go test ./internal/metrics -run Token` 覆盖：聚合、未知不写 0、维度上限、nil 安全。
- `go test ./internal/server -run Token`：一次 chat 请求后 handler 把 token 记进账本。
- `/metrics` 输出里能看到四个 `_total` 且带 `agent="..."`；未注入账本时**整块不出现**。
- 全量 `go test ./...` + `pre-commit -Fast` 全绿；`check-depth` 不回退。

## 停止条件

- 若 `check-depth` 因新增行数回退 → 拆文件，不 `-Update`。
- 若发现 `metrics` 已被别的包反向依赖 → 停手报告（依赖方向红线）。
