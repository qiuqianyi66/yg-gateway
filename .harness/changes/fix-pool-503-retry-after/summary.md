# fix-pool-503-retry-after — 池层 503 带退避值

## 改了什么

`internal/server/handler.go` 的末端错误写回处，新增 5 行：当 `status==503 && code=="no_healthy_account"`（池层选不到号、一个字节都没发上游）时，给响应加 `Retry-After: 2`。

不改任何已有状态码、文案、轮转逻辑。

## 为什么

从 DSH 真机流量里挖出来的（`D:\yg-gateway\data\request-logs\`，UA `deepseek-harness/0.2.2-rc.5`，937 条）：

- 失败 136 条：503 × 88、400 × 46、429 × 2
- **503 里 59 条 `account = "-"`**（池层拒绝，没选到号）
- 503 耗时 **P50 = 141ms、P10 = 92ms**——不是上游慢，是秒拒
- **64% 集中在 2026-12-01 21:56**：30 秒内 24 条，全部 `acct=-`、109-190ms
- 同期 21:00–21:11 同一个号 `.` **串行**执行 60 条，全部 200（耗时 6-29 秒）

并发上限（`D:\yg-gateway\config.json`）：`pool.global_max_in_flight = 6`、`pool.max_in_flight = 4`、两个 cn 号。

**因果**：DSH 突发并发 → 6 个全局槽打满 → 池层秒拒 503 → 客户端看到"服务端暂时不可用"立刻重试 → 槽位更满 → 雪崩。

`Retry-After` 是 HTTP 标准退避信号。加它不改网关行为，只是把"该等多久"从"客户端自己猜"变成"服务端说了算"。DSH 是否遵守未知，但成本是 5 行代码、零风险。

**为什么是 2 秒而不是更长**：槽位周转的单位是"一个请求跑完"（P50 12.8 秒 / 6 槽 ≈ 2.1 秒/槽），2 秒足够让一个槽释放；再长会让 DSH 白等。

**为什么不给上游 5xx 加**：上游报错的语义不是"稍后再来"，给退避值等于骗客户端。

## 怎么验证

- `go test ./internal/server -run TestChatCompletionsBehaviorSnapshot -v -count=1`
  - 子例 7（全池无可用号）新增断言：`Retry-After == "2"`
  - **新增子例 8**（上游 500）：断言 `Retry-After == ""`——反向钉住"不能给上游错误加"
- `go test ./...` 29 ok / 3 no_test / 0 fail；`gofmt` 无输出；`scripts/pre-commit.ps1 -Fast` 全过

## 怎么回滚

删 `handler.go` 里那 5 行 `if status == http.StatusServiceUnavailable && code == "no_healthy_account" { ... }`，删 `chatflow_test.go` 子例 8 与子例 7 里的两行断言。无状态、无配置。

## 没做的（明确的 unknown）

**没有改 `global_max_in_flight: 6 → 8`**。6 < 两个号 × `max_in_flight=4` = 8，全局槽确实是瓶颈，但调并发会改变上游请求节奏（风控面），不属于"顺手改"的范围。需要单独评估，归运维/DSH。

**没有实现"排队等待而非秒拒"**。那会拖长 TTFB，在 DSH 侧可能变成新的超时，风险大于收益。
