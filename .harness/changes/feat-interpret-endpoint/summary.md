# feat-interpret-endpoint — 对话解读端点

- 日期：2026-12-03
- 关联：`internal/server/interpret.go`、`internal/server/autoroute.go`

## 改了什么

新增 `POST /v1/interpret`：把一条入站请求（body 与 chat/completions 同形）翻译成结构化解读，供人和后续路由使用。

**并且接进主链路（2026-12-03 第二轮）**：每个 `/v1/chat/completions` 请求自动算一次解读，通过响应头暴露——
不需要客户端额外调用，任何 HTTP 客户端都能看到「网关怎么理解这条请求」：

```
X-YG-Task-Type: code_task
X-YG-Confidence: high
X-YG-Recommended-Model: deepseek-v4.1-flash
X-YG-Risk-Count: 1
```

实现要点：

- `chatPrep.interp` 存请求级解读；`prepareChatRequest` 解析视图后就地计算
- **零拷贝**：直接在 `system` / `messages` 原始字节上用 `bytes.Contains` 扫描，不拼接 3MiB 级字符串
- **只读**：发往上游的 body 一个字节不改（`TestChatInterpretDoesNotChangeUpstreamBody` 钉住）

输出字段：

- `task_type`：`code_task` / `analysis` / `long_text` / `chat`
- `confidence`：`high` / `medium` / `low`（只由命中强度决定，弱信号不冒充判定）
- `signals`：命中的短语条数、工具数
- `message_count` / `user_turns` / `tool_count` / `context_bytes`
- `recommended_model`：复用 `pickAutoModel`（长上下文 → glm-5.3，其余 flash）
- `risks`：疑似密钥明文（sk-/AKIA/ghp_）、疑似提示词注入短语、上下文超 3MiB
- `summary`：一句话中文摘要

**为什么是规则而不是让模型解读**：多一次调用就多 3–10 秒延迟和一份费用；"这条请求是什么形态"对确定性规则足够敏感。与 autoroute 的哲学一致（arXiv 2608.14641：收益来自选对档位，不是逐请求猜难度）。

**不改主链路**：端点只读观察，透明代理底线不动。

## 怎么验证

**单测**（`internal/server/interpret_test.go`）8 个：

- CodeTask（代码块 + 报错 → code_task/high）
- ToolTaskIsCode（tools 存在即代码任务）
- SecretRisk（sk- 明文告警）
- InjectRisk（ignore previous 告警）
- PlainChat（短消息 → chat，建议 flash）
- ContextRisk（超 3MiB → 风险 + 升档 glm-5.3）
- SummaryNotEmpty（分析类关键词 → analysis）

全绿；`go test ./...` 全量通过；`scripts/pre-commit.ps1 -Fast` 全过（53 个改动文件）。

**生产真实验证（2026-12-03 21:14 / 21:18，7863）**：

1. `/v1/interpret` 代码任务：`{"task_type":"code_task","confidence":"high","signals":["code_phrases:4"],"recommended_model":"deepseek-v4.1-flash"}`
2. `/v1/interpret` 密钥：`risks:["疑似密钥明文（sk-/AKIA/ghp_），确认是否需要脱敏"]`
3. `/v1/interpret` 超长：`context_bytes=3145858`、`recommended_model=glm-5.3`
4. **主链路自动头**（hash `6369AAAB3EAF11B0`）：真实 chat 请求返回 `X-YG-Task-Type: code_task` / `X-YG-Confidence: high` / `X-YG-Recommended-Model: deepseek-v4.1-flash`；含密钥请求返回 `X-YG-Risk-Count: 1`

## 怎么回滚

`git checkout -- internal/server/handler.go`，删 `internal/server/interpret.go` 与 `interpret_test.go`，重新部署。

## 未做 / 明确不做

- 未做模型级语义摘要（需要时调用方拿着解读结果再问一次）
- 未做主链路自动附解读（只读端点，不在 chat 响应里塞额外字段）
- 未做面板展示

## 第三轮：分类器（2026-12-03，magpie 源码蒸馏）

用户批评「只读 README、学习片面」，改为 clone magpie 逐文件读核心实现，蒸发出真正的语义分类器。

**读到的真实设计**（`internal/gateway/classify.go`、`rules.go`、`prompt.go`，8160 个 Go 文件）：

| magpie 设计 | 蒸馏到 yg-gateway |
|---|---|
| `classifyPrompt` 编号类别 + 只回数字 | `internal/server/classifier.go` 的 `classifyPrompt`：7 类意图（code_write/code_debug/code_review/ops/writing/analysis/chat）+ 4 档难度 |
| `classifyKeep=10min` 相同消息缓存 | `classifyCache`（map + TTL 10 分钟，>512 条清理） |
| `classifyRest=30s` 失败后静默 | `classifyQuiet`（全局静默期 30 秒） |
| 失败降级不阻塞 | `Source=fallback`，路由照走 |
| `RouterAgent="magpie-router/1"` 独立 UA | `User-Agent: yg-gateway-classifier/1` |
| 分类器调用走网关自己 | `SelfCall.Classify` 注入，HTTP 实现在 `cmd/server`（R6） |
| `turnRule` turn 内不变 | **未蒸馏**（yg 无 turn 概念，留作后续） |
| `prompt.go` 七类 token 拆分 | **未蒸馏**（ctxmap 已有粗分类，二次蒸馏待评估） |

**接入方式**：只在 `model=auto` 请求上触发（`resolveAutoModel`）；免费模型 `cn:hy4flash-free`（零积分）+ 2 秒超时；难度 4 时 `deepseek-v4.1-flash` 升 `glm-5.3`，与长上下文规则同向。

**新增响应头**：`X-YG-Intent` / `X-YG-Difficulty` / `X-YG-Classify-Source`。

**R6 修复过程**：初版用 `http.Client` 自调用被门禁拦下（出站未集中 `internal/upstream`）→ 改注入函数 `SelfCallConfig{Classify func(...)}`，HTTP 实现移到 `cmd/server/main_http_runtime.go` 的 `newSelfCall`（与 `opsagent_model.go` 同模式，cmd 例外允许出站）。

**顺带拆函数**（`check-depth.ps1` 阈值 120）：
- `prepareChatRequest` 165 → 92 行，抽出 `readAndParseBody`（读 body + 形状守卫 + 视图解析 + 解读）
- auto 块抽成 `resolveAutoModel`（`autoroute.go`）
- `buildHTTPRuntime` 151 → 90 行，SelfCall 闭包抽成 `newSelfCall`

**验证**：`classifier_test.go` 6 个测试（ParseClassification / CachesRepeatedMessage / FailsClosedAndSilences / OffWithoutSelfCall / LastUserMessage）；`go test ./...` 全绿；`pre-commit.ps1 -Fast` 全过（54 个改动文件）；`check-depth.ps1` oversizeFuncs 0。

**回滚**：删 `internal/server/classifier.go` + `classifier_test.go`，`git checkout -- cmd/server/main_http_runtime.go internal/server/{chatflow,autoroute,handler,interpret}.go`。

## 第三轮实测修掉的三个真 bug（2026-12-03 晚）

首次部署后生产实测三连 fallback，逐个定位：

| # | 现象 | 根因 | 修法 |
|---|---|---|---|
| 1 | `src=fallback`，1.4s 秒失败 | `listen` 是 `127.0.0.1:7863`，`TrimPrefix(":")` 不生效，拼出 `http://127.0.0.1:127.0.0.1:7863/...` 非法 URL | `net.SplitHostPort(cfg.Listen)` 取端口 |
| 2 | 手工直调免费模型 content 为空 | `cn:hy4flash-free` 是 `only_reasoning`：先吐 150–250 token reasoning 再给 content；`max_tokens: 8` 在 reasoning 中途截断 | `max_tokens` 512（`ClassifyMaxTokens`），超时 2s→5s |
| 3 | `diff=4` 但 `X-YG-Recommended-Model` 仍是 flash，实际却调了 glm-5.3 | 升档后没回写 `p.interp.Recommended` | 升档后同步写回 |

**再加一条架构修正**：同步分类实测 2.6–5.8 秒/请求（免费 reasoning 模型慢），改为非阻塞——
`classifyQuick` 缓存命中立即返回，未命中后台 goroutine 算（`classifyInflight` 防同消息并发），
本次返回 `Source=pending`，下一次同消息命中 `cache`。实测首次 1.83s、二次 1.86s。

**生产验证（hash `C647BFF5B5EC8EE1`，7863）**：

```
第1次 src=pending                                  [1.83s]
第2次 src=cache intent=code_debug diff=2           [1.86s]
重构消息：intent=code_review diff=4 rec=glm-5.3    实际模型 glm-5.3 ✓（自动升档）
闲聊：intent=chat diff=1
```

**遗留提醒**：生产 `config.json` 的顶层 `api_key` 仍是 44 位老 key（用户以为已清空）。
`internalAPIKey` 会优先返回它，分类器因此用的是无 realm 约束的老 key。功能不受影响
（`api_keys` 里还有 dsh/cn），但白名单约束在这条路径上不生效。
