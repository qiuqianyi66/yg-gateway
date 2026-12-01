# feat-agent-token-ledger（Agent 网关 P0）

日期：2026-11-30　状态：代码与测试完成，**未提交、未部署**

## 改了什么

- 新增 `internal/metrics/tokens.go`：`TokenLedger`（按 `agent` 聚合 prompt / cache_hit /
  cache_miss / cache_miss_unknown / requests），维度上限 64（第 65 个并入 `unknown`）。
- `/metrics` 新增四组计数器：`agent_prompt_tokens_total`、`agent_cache_hit_tokens_total`、
  `agent_cache_miss_tokens_total`、`agent_cache_miss_unknown_total`（label 只有 `agent`）。
  名字带 `agent_` 前缀，避免与既有 `tokens_total{kind="prompt|completion"}` 混口径。
- 装配：`server.Config.Tokens` ← `observability.tokens`（`cmd/server/main_observability.go`）；
  handler 收口 defer 里把同一条 `reqlog.Event` 喂给账本，**不二次解析响应**。
- 四态：miss 未知 → 只 +1 `_unknown`，miss 不累加；该 agent 的
  `agent_cache_miss_tokens_total` 样本**整行不出**（写 0 会被 PromQL 当真值算进命中率分母）。

## 为什么只做这一件（门 1 的纠错）

上一版研究里「没有按 agent 归因」「命中率不可见」「413 不给差额」三条都不成立：
`agent_kind` + `session_fp` 已在 `reqlog.Event`；`/status.agent_profile` 已按 agent 聚合并带
cache_hit/miss（`internal/reqlog/profile.go`）；413 message 已写估算值与上限
（`guardrail.go:384-386`）。真正缺的是**时间序列**——`/metrics` 此前没有任何 token 计数。
研究文档与计划文档均已按实测改写。

## 怎么验证

- `internal/metrics/tokens_test.go`（5 条）：聚合、空 agent→unknown、miss 未知不写 0、
  维度上限、nil 安全、暴露文本（含「未知 agent 无 miss 样本」的反向断言）。
- `internal/server/token_ledger_test.go`（2 条）：一次 chat 后账本恰好 1 行、prompt=1
  （来自上游 usage，不是估算）、agent=unknown（测试无 UA）；未注入账本时请求不受影响。
- 门禁：`go test ./...` 全绿；`go vet` 0；`gofmt -l` 空；`pre-commit -Fast` 11/11；
  `check-harness` 0 断链。

## 回滚

删 `internal/metrics/tokens.go` 与两个测试文件，回退 `handler.go` 的 Config 字段与 defer
三行、`metrics_handler.go` 一段、`main_observability.go` / `main_http_runtime.go` 各一行。
无配置项、无数据迁移、不触碰上游报文（R8 零改动）。

## 未覆盖

- tool 调用级指标、能力路由、`Idempotency-Key`、`X-Thread-Id` → 研究文档 P1。
- `/metrics` 的 agent 标签来自 UA 分类（inference，客户端可伪造），不是身份认证。
