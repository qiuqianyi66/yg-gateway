# feat-gemini-compat — F1–F3 Gemini 兼容入口

- 日期：2026-12-11
- 类型：新增协议面（不改既有端点行为）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F1–F3

## 改了什么

1. `internal/server/gemini.go`（新）— 协议翻译层，与 anthropic.go 同构：
   - `GET /v1beta/models`：把 `/v1/models` 同一份目录映射成 `models/<id>` +
     `supportedGenerationMethods`（只报 generateContent / streamGenerateContent，
     不谎报 embedContent）。
   - `POST /v1beta/models/{model}:generateContent`：Gemini contents →
     OpenAI messages（`model` → assistant、systemInstruction → system、
     generationConfig.temperature/maxOutputTokens/topP 透传）→ 内存调
     `chatCompletions` → 转回 Gemini 信封（candidates/usageMetadata/finishReason）。
   - `:streamGenerateContent`：逐 OpenAI SSE chunk 转 Gemini SSE；**延迟发 200**，
     首个正常 chunk 前失败仍能回真实 HTTP 状态（Google 错误信封）；已开流后
     失败发流内 error 事件。
2. `internal/server/handler.go` — 注册两条路由；`notFound` 拆到 `notfound.go`
   （maxFileLines 棘轮 801 不回退）。
3. 明确拒绝（400 说明原因，不静默丢字段）：inlineData/fileData 多模态、
   functionCall/functionResponse 工具形状、非 user/model 角色。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 请求翻译（system/多轮/参数） | `go test ./internal/server -run TestTransformGeminiToOpenAI` | ok |
| 路径解析（models/ 与 cn: 前缀） | `TestGeminiModelAction` | ok |
| 路由非流式（真实 provider 出站） | `TestGeminiGenerateRouteNonStream` | ok |
| 路由流式（delta/终帧/usage） | `TestGeminiGenerateRouteStream` | ok |
| /v1beta/models 目录 | `TestGeminiModelsRoute` | ok |
| 错误信封（404/400） | `TestGeminiGenerateRouteErrors` | ok |
| 全量门禁 | `scripts/pre-commit.ps1` | 见提交说明 |

## 明确没做

- 多模态（inlineData/fileData）与工具调用：形状不同，单开一刀；当前 400 明确拒绝。
- `countTokens` / `embedContent` / `cachedContents`：不在 F1–F3 范围。
- 不做 Gemini 原生 `?key=` 鉴权：统一走网关 Authorization（withAuth）。

## 怎么回滚

`git revert` 本提交；两条路由随之消失，既有 `/v1/*` 零改动。
