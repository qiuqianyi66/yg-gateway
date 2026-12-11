# feat-provider-anthropic — F7 provider kind=anthropic

- 日期：2026-12-11
- 类型：新增协议族（不改既有 provider 行为）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F7（依赖 F1–F3）

## 改了什么

1. `internal/provider/provider.go` — 新增 `KindAnthropic`（`"anthropic"`）。
2. `internal/upstream/anthropic.go`（新）— `AnthropicEndpoint`：URL 三种写法归一、
   `x-api-key` + `anthropic-version` + Bearer 兼容头、`Do` 出站（R6 收口）。
3. `internal/server/provider_anthropic.go`（新）— 双向协议翻译：
   - 请求：OpenAI chat → Anthropic Messages（system 合并、连续同角色合并、
     `max_tokens` 缺省 4096、temperature/top_p 透传）；
   - 非流式：Anthropic `content[].text` + usage → OpenAI `choices`/`usage`；
   - 流式：`message_start` / `content_block_delta` / `message_delta` / `message_stop`
     → OpenAI chunk + 终帧 usage + `[DONE]`；缺 `message_stop` 判失败（不伪装正常）。
   - 凭证优先级与 F9 key 环复用；401/403 轮询 key 冷却；错误走 `classifyProviderFailure`。
4. `internal/server/chatrun.go` — provider 分派：`ep.Kind=="anthropic"` 走新适配器，
   其余仍走 `serveProviderCompat`。
5. `cmd/server/config.go` — `kind` 白名单接受 `anthropic`；README 补写法与边界。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| OpenAI 入口 → Anthropic 上游（非流式） | `go test ./internal/server -run TestAnthropicProviderNonStream` | ok（x-api-key/anthropic-version/usage/stop） |
| 流式事件序 | `TestAnthropicProviderStream` | ok（delta/terminate/[DONE]） |
| `/v1/messages` 入口 → Anthropic 上游 | `TestAnthropicProviderViaMessagesEndpoint` | ok（message_start→delta→message_stop 顺序） |
| 图片块明确 400 | `TestTransformOpenAIToAnthropicRejectsImage` | ok |
| 全量门禁 | `scripts/pre-commit.ps1` | 待跑 |

## 明确没做

- 多模态 / 工具调用：明确 400，不静默丢字段。
- Anthropic `thinking` / `tool_use` 块：忽略，不伪装成 OpenAI tool_calls。
- 不做 Anthropic 原生 `/v1/messages` 直通（入站已有 anthropic.go，出站统一走 OpenAI 内部形状）。

## 怎么回滚

`git revert`；`kind` 白名单回到两值，既有 openai_compat/ark 零改动。
