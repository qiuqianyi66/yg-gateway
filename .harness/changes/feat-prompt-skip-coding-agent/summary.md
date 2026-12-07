# feat-prompt-skip-coding-agent — 对 coding agent 不追加网关 persona

## 改了什么

`internal/server/chatflow.go` 的 `prepareOutbound` 增加 `agentKind string` 参数；
`append` 分支增加条件 `agentKind != AgentKindDeepSeekHarness`。
`internal/server/handler.go:748` 调用点传 `ClassifyAgentKind(r.UserAgent())`。

新增 `internal/server/chatflow_prompt_skip_test.go`（2 子例），用 `roundTripFunc`
捕获上游实际收到的 body 做断言——既有 `newFakeUpstream` 的 behavior 回调只收
Authorization，拿不到 body，无法验证改写结果。

## 为什么

生产配置是 `prompt.mode = "append"`，`prompt.file = D:/yg-gateway/persona.md`
（834 字节，人格「小代码酱」）。`append` 的语义是**保留客户端原 system，额外插一条**
网关 system——所以每条 DSH 请求最终带两条 system。

对 coding agent 这是纯负担：

- **语义冲突**：persona 写「中间过程用英文，最终回复中文」，是给通用 chat 助手定的；
  DSH 自带项目规范、工具约定、语言策略，两条 system 打架。
- **防误报价值为零**：`append` 不删原 system，客户端指纹原文还在，该撞 11128 还是会撞。
  真机复核 937 条 DSH 请求，**0 条**命中 11128。
- **白占 token**：约 400 token/请求，在 42 万 token 的 P50 里占比小，但没有任何收益。

## 怎么验证

- `go test ./internal/server -run TestAppendPromptSkippedForDeepSeekHarness -v`：
  - `deepseek-harness/0.2.2-rc.1 ...` UA → 上游 body **不含** persona，且 `DSH-OWN-SYSTEM` 逐字保留
  - `curl/8.5.0` UA → 上游 body **含** persona，原 system 也保留
- `gofmt -l ./cmd ./internal` 无输出
- `go vet ./...` exit 0
- `go test ./...` 29 包 ok / 0 fail

## 怎么回滚

删 `prepareOutbound` 的 `agentKind` 参数与调用点实参、`append` 分支上的
`&& agentKind != AgentKindDeepSeekHarness`、以及 `chatflow_prompt_skip_test.go`。无状态。

## 注意（unknown）

- 「persona 冲突导致答得不贴合」目前是**推断**，没有 A/B 量化（同一 prompt 带/不带
  persona 的输出对比未做）。落地依据是结构性论证 + 零防误报价值，不是实测准确度增益。
- 若将来有 coding agent 依赖网关 persona 补充语言约束，这条跳过会改变其行为——
  目前 `deepseek_harness` 是唯一被排除的 kind，其余客户端不受影响。
