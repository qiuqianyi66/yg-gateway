# feat-agent-tool-calls（Agent 网关 P1-1）

日期：2026-11-30　状态：代码与测试完成，**未提交、未部署**

## 改了什么

- 新增 `internal/metrics/tools.go`：`ToolLedger`（按 tool 名计数，维度上限 64，溢出并入
  `unknown`，nil 安全），暴露 `tool_calls_total{tool="..."}`；空账本整块不出。
- 新增 `internal/server/toolcalls.go`：非流式从 `choices[].message.tool_calls[].function.name`
  取名字（缺名 → `unknown`，不猜），在 `RepairAggregatedResponse` **之后**取，才数得到
  被还原出来的调用。
- 流式：`internal/upstream/stream.go` 新增 `WithToolCallObserver`，回调点挂在
  `writeChunk` 的 `stripToolCallNames` **之前**——name 只在首片出现，挂在出口只能看到
  分片、数不出次数。观察者只读，不改进出站字节（R8 零改动）。
- 装配：`server.Config.Tools` ← `observability.tools`；`/metrics` 紧跟 token 账本一段。

## 怎么验证

- `internal/metrics/tools_test.go`（5 条）：聚合排序、空名→unknown、维度上限、nil 安全、
  暴露文本（含「空账本不输出指标块」反向断言）。
- `internal/server/toolcalls_test.go`（3 条）：
  - 流式两片（name 只在首片）**恰好记 1 次**——牙齿：把观察者挪到出口/删掉 → 0；
    去掉 per-index 去重 → >1；
  - 非流式解析：`grep` + 缺名 `unknown` 各 1；
  - 未注入账本时透传不变（零回归）。
- 门禁：`go test ./...` 全绿；`go vet` 0；`gofmt -l` 空；`pre-commit -Fast` 11/11
  （中途拦过一次 R10：回放写失败曾用 `_, _` 吞错，已改成显式判错 + 留痕）。

## 回滚

删 `internal/metrics/tools.go`、`internal/server/toolcalls.go` 与两个测试文件；回退
`stream.go` 的 `onToolCall`/`noteToolCalls`、`chatrun_serve.go` 两处、`handler.go` Config 一行、
`metrics_handler.go` 一段、两个 main 文件各一行。无配置项、无迁移。

## 未覆盖

- tool 调用的**参数与耗时**（v2）：要给每帧打时间戳并解析 arguments 拼接，流式热路径变重。
- 工具名是可伪造标签（客户端/模型决定），只用于观测，不做准入。
