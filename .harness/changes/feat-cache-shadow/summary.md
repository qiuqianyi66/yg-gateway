# feat-cache-shadow — F4 缓存影子统计

- 日期：2026-12-11
- 类型：纯观测（响应字节与账号计数不变）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F4（F5 需本项 ≥15%）

## 改了什么

1. `internal/server/cacheshadow.go`（新）— 进程内指纹表：
   - 指纹 = 裸模型名 + `\x00` + 请求体原文的 SHA-256；
   - TTL 10min、容量 2048（超出先清过期再淘汰任意一条，防御无界内存）；
   - `note` 只在 chatCompletions 阶段①之后调用，不读/改响应。
2. `internal/server/handler.go` — Handler 持有 `cacheShadow`，`NewHandler` 初始化。
3. `internal/server/metrics_handler.go` — 暴露
   `yg_cache_requests_total`（分母）与 `yg_cache_hit_potential_total`（潜在命中）。
   命中率 <15% 不做 F5。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 重复指纹计数 / 换模型不算 | `go test ./internal/server -run TestCacheShadowPotentialHits` | ok |
| TTL 过期不算 | `TestCacheShadowTTLExpires` | ok |
| 容量上界 | `TestCacheShadowBounded` | ok |
| nil 安全（测试字面量 Handler） | `TestCacheShadowNilSafe` | ok |
| 指标文本 | `go test ./internal/server -run TestMetricsHandler` | ok |

## 明确没做

- 不缓存、不改响应、不省上游调用——只统计。
- 失败重试也会被计为「潜在命中」：这是上限，不是可省成本；F5 落地必须只让成功响应入缓存。
- 手工构造的 `Handler{}` 字面量不初始化该字段（note/snapshot 均 nil-safe）。

## 怎么回滚

`git revert`；无配置、无数据迁移。指标消失不影响任何请求路径。
