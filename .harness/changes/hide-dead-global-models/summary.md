# hide-dead-global-models — 隐藏 global 域实测不可用的 15 个模型

## 改了什么

`internal/server/models_handler.go` 的 `hiddenGlobalListingIDs` 表新增 15 个裸模型 id，
使 `/v1/models` 默认列表不再列出它们（**只隐藏、不删除**，手动 `model=global:<id>` 仍可路由：

- `hy3`、`quick-answer`、`hy4flash`、`hy4std`、`glm-5.4`、`step-5`、`max-model`、
  `gemini-4-hydrogen`、`gemini-4-argon`、`gpt-6.1-terra`、`gpt-6.2-astra`、`gpt-6.2-sol`
  → 400 `model_not_found`
- `hy4-preview-f`、`hy4flash-free`、`wb-lite` → 400 `model_unavailable`

## 怎么验证

1. 2026-12-03 用 global key 对 27 个 global 模型逐个实测 `POST /v1/chat/completions`
   （max_tokens=4）：12 个 200，15 个失败（8 model_not_found / 5 model_unavailable / 2 无健康账号）。
2. 换版后 `GET /v1/models`：global 条目 27 → 12，总条目 46 → 31。
3. `go test ./internal/server -run Model -count=1` 通过；gofmt 无输出。

## 怎么回滚

从 `hiddenGlobalListingIDs` 删掉这 15 行，重新构建并按 `scripts/deploy-prod.ps1 -Exe <旧 exe>` 换回；
本次部署前备份由 deploy 脚本落在 `D:\yg-gateway\`（报告 `data\logs\deploy-prod-20261203-204033.json`）。

## 注意

构建在 `git worktree add --detach HEAD` 的干净副本里完成（当时主工作区有其它会话的 12+ 个未提交文件），
因此换上的二进制 = HEAD(a9c1695) + 本改动，**不含**任何并行会话的 WIP。
