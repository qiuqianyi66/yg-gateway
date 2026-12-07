# PLAN — 竞品补位与功能广度（门 1 需求分析，2026-12-05）

> 状态：**门 1 产物，待批（未写一行代码）**。本文不替代 `docs/COMPETITIVE-ANALYSIS.md`（2026-10-11 版），
> 那份回答「凭什么选你」，这份回答「广度往哪补、补到哪停」。

## 0. 一句话

广度只补**会让客户端接不上**的那一层（协议面），不补**会让你变成另一类产品**的那一层（计费/多租户/多模态）；
唯一值得为「养号」加的广度是**响应缓存**——它直接等于「同一个 prompt 不重复烧积分」。

## 1. 证据基线（2026-12-05 实跑，非记忆）

| 项 | 实测结果 | 出处 |
|---|---|---|
| 对外端点 | chat/completions、messages、messages/count_tokens、responses、interpret、models、status、metrics、healthz | `internal/server/handler.go:284-292` |
| 面板 API | 39 个，全部经 `p.api()` 强制鉴权 | `internal/panel/routes.go:40-82` |
| 配置面 | listen/api_key/api_keys/model_aliases/alerting/fallback/providers/guardrails/opsagent/drift/pool… | `cmd/server/config.go:46-128` |
| provider 种类 | `kind` 仅 `ark`、`openai_compat`；preset 仅 `ark`、`cerebras` | `internal/provider/provider.go`、`cmd/server/config.go:482-516` |
| 多 Key 治理 | models 白名单 / realm / rpm / 月 token 配额 / group / allowed_cidrs / usage_alert_tokens | `cmd/server/config.go:581-597` |
| 告警 | webhook + 阈值 + 去重窗口 | `cmd/server/config.go:74-86` |
| `/metrics` | 自实现 Prometheus 文本格式（非 OTel SDK） | `internal/server/metrics_handler.go:1,179` |
| 全仓 grep 0 命中 | `generateContent`、`v1beta`、`embeddings`、`rerank`、`images/generations`、`audio/`、`otlp`、`opentelemetry`、`semantic cache`、`/v1/models/{id}`、响应缓存 | 本轮 grep，`internal/` + `cmd/` |

结论：**协议面 = OpenAI(chat/responses) + Anthropic(messages) 两条**。Gemini 面完全空缺，缓存层完全空缺，
模型详情端点缺失，embedding/多模态上游能力无证据。

## 2. 竞品矩阵（按能力维度，不按项目吹）

| 维度 | New API | One API | LiteLLM | CLIProxyAPI | FreeGate | YG 现状 |
|---|---|---|---|---|---|---|
| 协议互转 | OpenAI / Claude / Gemini 三向 | OpenAI 为主 | 100+ 原生 | OpenAI/Gemini/Claude 入口 | OpenAI 兼容 | **OpenAI + Anthropic** |
| 上游接入 | 渠道（含 Azure/Gemini/自定义） | 多渠道 | 100+ | 多账号 OAuth | 13–25 家免费层 | CodeBuddy + `openai_compat`/`ark` |
| 失败转移 | 加权随机 + 重试 + 故障禁用 | 多渠道重试 | router fallbacks | 账号轮询 | 熔断 + 轮转 | 熔断 + half-open + fallback 级联 |
| 缓存 | 缓存计费（非缓存内容） | 无 | 语义/精确缓存 | 无 | 磁盘缓存 | **无** |
| 下游治理 | 用户/分组/倍率/额度/兑换码 | 额度/IP/模型 | key 预算（美元） | 账号配额 | 无 | 多 Key + IP + 配额（**无计费**） |
| 观测 | 日志 + 看板 | 日志 | OTel/Langfuse 集成 | 用量看板 | 面板 + RPM 图 | Prometheus + P50-P99 + reqlog |
| 客户端 | 通用 | 通用 | 通用 | AI 编程工具 | 通用 | Codex / Claude Code / Cursor |

来源：New API 官方 changelog 与第三方横评（OpenAI/Claude/Gemini 互转、渠道加权随机+故障禁用、令牌分组、按量/按次/缓存计费、兑换码/支付、图片任务插件）；
CLIProxyAPI 的 pkg.go.dev 页面（Go、OAuth 多账号、配额追踪）；FreeGate 的 Product Hunt 自述（13+/25 provider 轮转、熔断、磁盘缓存）。
One API「2026-01-09 后无提交」为二手转述，标 **inference**，未实跑核验。

## 3. 差距三分法

**A 必须补（table stakes：缺了客户端直接接不上）**

- Gemini 协议入口（`/v1beta/models`、`:generateContent`、`:streamGenerateContent`）。Gemini CLI、部分 IDE 插件只讲这个协议；New API 已三向互转，YG 缺这一面等于把一整类客户端排除在外。
- `GET /v1/models/{id}`：OpenAI 规范端点，部分 SDK/探针会打；当前只有列表。

**B 可补（贴养号护城河，但必须先有证据）**

- 响应缓存（精确匹配）：FreeGate/New API 都有，YG 缺。它在你这里不是"性能功能"而是"积分功能"——同 prompt 二次请求不该再烧一次积分。但命中率未知，**先影子统计再实装**。
- Anthropic 原生上游 kind：让 `fallback` 能兜住 Claude Code（现在 fallback 只会说 OpenAI 协议）。

**C 明确不做（做了就不是 YG）**

| 不做项 | 理由 |
|---|---|
| 计费/充值/兑换码/用户系统 | 明确不是多租户派发平台，这是 New API 的战场 |
| 图片 / 音频 / 视频端点 | 上游 CodeBuddy 无此能力（grep 0 命中，未探测到 API），做出来是空壳 |
| 语义缓存 | 依赖 embedding，上游无 embedding 证据，且命中率与误命中风险都未测 |
| 面板 i18n | 路线图已有，属打磨不属广度 |
| OTLP/trace 全套 | 已有 Prometheus + reqlog；接 OTel 是给「多实例可观测平台」用的，与单机定位不匹配（`task_id` 维度走 reqlog 更省） |

## 4. 功能点（F 编号，每条约 4h）

### F1 · Gemini 发现面 `GET /v1beta/models`（4h）
- GWT-1：Given 网关正常 + 有效 key，When `GET /v1beta/models`，Then 200，`models[].name` 前缀为 `models/`，集合与 `/v1/models` 的 `data[].id` **完全相同**。
- GWT-2：Given 无 key / 错 key，Then 401，body 为 Gemini 形状 `{"error":{"code":401,"status":"UNAUTHENTICATED"}}`。
- GWT-3：Given `?key=<有效 key>`，Then 与 `Authorization: Bearer` 同等放行（常量时间比较不变）。

### F2 · 非流式 `POST /v1beta/models/{model}:generateContent`（4h）
- GWT-1：同一 prompt 分别打 `/v1/chat/completions` 与 `:generateContent`，后者 200 且 `candidates[0].content.parts[*].text` 非空。
- GWT-2：`usageMetadata.totalTokenCount` 与同一上游返回的 `usage.total_tokens` **相等**（同一账号同一模型，只做映射不做重算）。
- GWT-3：未知模型 → 404 `{"error":{"status":"NOT_FOUND"}}`，不是 500。

### F3 · 流式 `:streamGenerateContent?alt=sse`（4h）
- GWT-1：SSE 每块 `data: {...}`，首块含 `role`，末块 `finishReason` 非空。
- GWT-2：客户端中断后，fake upstream 计数器 5s 内归零（goroutine 无泄漏，R9）。

### F4 · 缓存影子统计（4h，不改任何响应字节）
- GWT-1：`cache.shadow=true` 跑 S1–S8 后，`/metrics` 出现 `yg_cache_lookups_total`、`yg_cache_hit_potential_total`。
- GWT-2：同一请求打两次，响应体字节完全一致、无 `X-YG-Cache` 头（证明影子不生效）。
- 产物：真实命中率一个数字。**<15% 则 F5 不开工**。

### F5 · 精确响应缓存（4h + 4h，依赖 F4 数据）
- GWT-1：`cache.enabled=true`、`temperature=0`、无 `tools`、非流式，同 key 同 body 第二次 → 200 + `X-YG-Cache: hit`，且该账号 `/status` 请求计数**不增**。
- GWT-2：`temperature>0`、流式、带 `tools`、带 `Idempotency-Key` 的请求永不命中。
- GWT-3：缓存键含模型+body 摘要+key 指纹，跨 key 不共享（防越权读到别人的回答）。

### F6 · `GET /v1/models/{id}`（2h）
- GWT：存在 → 200 `{"id":...,"object":"model"}`；不存在 → 404 `{"error":{"code":"model_not_found"}}`；与 `/v1/models` 条目一致。

### F7 · provider `kind=anthropic`（4h，F1-F3 之后再排）
- GWT：`providers[]` 配 `kind=anthropic` 且池空时，`/v1/messages` 按 Anthropic 协议转发（fake upstream 断言 `x-api-key`、`anthropic-version` 头存在），SSE 事件序 `message_start → content_block_delta → message_stop` 完整。

## 5. 排期（按依赖）

| 块 | 内容 | 前置 |
|---|---|---|
| D1 | F6 + F1 | 无 |
| D2 | F2 + F3 | F1 |
| D3 | F4（影子）→ 看数 → 决定 F5 | D2 后可并行 |
| D4 | F5（若命中率达标） | F4 报告 |
| D5 | F7 | F1-F3 稳定 |

## 6. 承重墙与红线（本次触及即声明）

- **承重墙（默认不改）**：`internal/pool` 选号与冷却、`internal/upstream` 报文构造、`internal/httpauth`、`internal/usage` 归因、`panel.api()` 注册期鉴权。
- **R8**：`wb2api-<ms>` conversationId、`chatcmpl-wb2api` 哨兵、三段式 UA 一律不动。Gemini 面只在**入站/出站转换层**新增文件，不碰这三处。
- **依赖**：Gemini 转换手写，不引 Google SDK（保持单二进制 + 直接依赖个位数）。
- **新端点必须走 `withAuth`**，并纳入 notfound/CORS 断言测试。

## 7. 待确认（5 条，带推荐）

| # | 问题 | 推荐 | 理由 |
|---|---|---|---|
| Q1 | 先做协议面（F1-F3+F6）还是先做缓存（F4-F5） | **协议面先** | 「别人有我没有」是丢客户端；缓存收益未测，属赌 |
| Q2 | Gemini 端点用哪种鉴权 | **`x-goog-api-key` 头 + `?key=` 都收**，复用现有 key 体系 | Gemini CLI 默认走这两条；不引入第二套 key |
| Q3 | 缓存默认值 | **默认关，先 shadow 跑一轮** | 命中率未知；缓存与「按请求观测用量」有语义冲突，需数据 |
| Q4 | F7 是否现在排 | **先不排，等 F1-F3 上线后看有没有人真用 Claude Code 兜底** | provider kind 增加维护面，需求未证 |
| Q5 | 缓存命中是否计入 `/v1/models` 的用量归因 | **不计入账号、单独计入 `realm=cache`** | 否则养号决策被缓存污染 |

## 8. 审批门

📋 需求分析已存 `docs/plans/2026-12-05-breadth-competitive-analysis.md`

1. ✅ 批准执行（按 Q1-Q5 推荐）
2. 📝 修改（指出改哪条 F / 哪条 Q）
3. ❌ 放弃

等待明确决策——「继续」≠ 批准。
