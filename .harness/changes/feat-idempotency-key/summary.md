# feat-idempotency-key（Agent 网关 P1-3）

日期：2026-11-30　状态：代码与测试完成，**未提交、未部署**

## 改了什么

- 新增 `internal/server/idempotency.go`：进程内 60s 幂等窗口，作用域 = 下游 Key 身份
  （未启用鉴权 `anon`）+ 请求头 `Idempotency-Key`，指纹 = body 的 sha256。
- 语义：
  - 同 key 同 body，且首个已完成 → 回放状态码/body，加 `X-Idempotent-Replay: 1`，
    **不再打上游**（一次抖动不能扣两次积分）；
  - 同 key 不同 body → `400 idempotency_conflict`（这是客户端 bug，不是重试）；
  - 同 key 同 body 但首个在飞 → `409 idempotency_in_progress` + `Retry-After: 1`
    （不做请求合并：要等另一个 goroutine 的写结果，复杂度不值）；
  - 失败响应（非 2xx）**不缓存**，重试能真重试；
  - 只缓存 ≤256KB 的 2xx，总量 ≤16MB，内存 LRU，不落盘（重启即清）。
- 刻意只覆盖**非流式** chat：流式回放半截流比重做更糟；带 `stream:true` 一律忽略。
- 挂载点：`chatCompletions` 阶段①之后（此处才有 stream 标记与完整 body，且尚未写出任何
  字节），用 `captureWriter` 旁路抓响应，不改写字节。

## 怎么验证

- `internal/server/idempotency_test.go`（5 条）：
  - 同 key 同 body 两次：上游命中 **1**、第二次 body 与首次逐字节相同、带回放头
    （牙齿：删幂等分支 → hits=2 且无头）；
  - 同 key 异 body → 400 `idempotency_conflict` 且不打上游；
  - 流式带 key → 上游 2 次（忽略幂等）；
  - 不同下游 Key 同字符串 → 互不冲突（作用域隔离，否则 A 能读到 B 的响应）；
  - 失败响应不落缓存（否则重试被 409 挡死）。
- 门禁：`go test ./...` 全绿；`go vet` 0；`gofmt -l` 空；`pre-commit -Fast` 11/11
  （R10 曾拦下回放写失败的 `_, _`，已改成显式判错 + 日志）。

## 回滚

删 `internal/server/idempotency.go` 与测试；回退 `handler.go` 的 `idem` 字段、构造一行与
幂等分支。行为回到「重试即重做」的旧语义，无配置项、无迁移。

## 未覆盖

- 多实例部署时窗口不共享（进程内）：同一 key 打到不同实例各做一次。要跨实例需 Redis，
  与「单二进制零依赖」定位冲突，暂不做（`redisstore` 存在，但幂等窗口刻意不接）。
- 流式、`/v1/messages`、`/v1/responses` 不幂等（只承诺 chat 非流式）。
