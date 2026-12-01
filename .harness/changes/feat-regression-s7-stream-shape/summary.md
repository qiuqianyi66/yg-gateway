# feat-regression-s7-stream-shape（S7 补流式块结构断言）

日期：2026-12-01　状态：5 条新断言实测通过（58 块 / 0 坏块）

## 为什么

S7 原来只验两件事：5/5 请求 200、响应以 `data: [DONE]` 收尾。于是 `object` 被改名、`delta`
字段缺失、同一条流里 `id` 每块不一致 —— 这些都能照样通过，而 OpenAI 客户端解析
`chat.completion.chunk` 时会炸。入站侧（`internal/server`）恰是最常改的包。

## 改了什么（`scripts/yg-regression-test.py` 的 `s7_stream`）

只对**第一条**流做结构校验（够用、省输出），新增 5 条断言：

| 断言 | 实测值（2026-12-01） |
|---|---|
| 每块都是合法 JSON | chunks=58，坏块=0 |
| 所有块 `object == chat.completion.chunk` | 只有一个取值 |
| 同一条流 `id` 一致且非空 | 不同 id 数=1 |
| `delta.content` 拼接后非空 | len=125 |
| 至少一块带已知 `finish_reason` | `['stop']` |

**刻意不断言**：块数（取决于回答长度）、`usage` 是否在末块（实测在末块，但 OpenAI 只在
`stream_options.include_usage` 时保证，写死会造红）。

## 怎么验证

```
python scripts/yg-regression-test.py --auto-free-model -n 2 --skip S3,S4,S5,S6,S8,S9
→ [PASS] 5/5 SSE 完整 5/5
→ [PASS] S7 每块都是合法 JSON chunks=58 坏块=0
→ [PASS] S7 object=chat.completion.chunk / id 一致 / delta 拼接非空 / finish_reason
→ PASS 12 | FAIL 0 | SKIP 0，exit 0
```

## 回滚

删 `if first_text:` 那一段即可，回到「只验 [DONE]」。

## 未覆盖

- 只查第一条流（不是全部 5 条）：目的是契约形状，不是抽样统计。
- 不校验 `delta.role` 是否只在首块出现（实测首块带 role、后续仅 content，但不算稳定契约）。
- 工具调用（tool_calls）流式分片未覆盖：当前没有该场景用例。