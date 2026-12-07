# feat-agent-kind-dsh — 识别 DeepSeek Harness 流量

## 改了什么

`internal/server/agentkind.go` 闭词表新增 `deepseek_harness`，匹配 `deepseek-harness` 或 `dsh-profile/`。

同步三处：分类器常量 + `ClassifyAgentKind` switch + `agentkind_test.go` 表（3 条真实 UA 用例）；
另按既有注释要求更新 `docs/prd/REQ-agent-traffic-profile-2026-10-26.md` 的词表。

## 为什么

2026-12-02 复核生产 reqlog 发现 DSH 是网关的**主要下游**（11-30 全量 194 条 + 12-01 的 743 条 = 937 条），
但 `agent_kind` 全部落 `other`——和「不认识的客户端」混在一个桶里，导致：

- `/status` 的 `agent_profile.by_agent` 看不出 DSH 占多少
- `metrics.Tokens` 的按 agent 聚合里 DSH 的 54 万 token 级请求记在 `other` 名下

真实 UA：`deepseek-harness/0.2.2-rc.5 (+https://github.com/deepseek-ai/deepseek-harness) dsh-profile/desktop`

这是纯分类增益：不改任何路由、计费、限流行为，只是让已有流量落到正确的桶里。

## 怎么验证

- `go test ./internal/server -run TestClassifyAgentKind -v -count=1`：19 条用例全 PASS，含 3 条新用例
  - 完整真实 UA → `deepseek_harness`
  - `deepseek-harness/0.2.2`（无 dsh-profile）→ `deepseek_harness`
  - `something/1.0 dsh-profile/cli`（只有 profile 段）→ `deepseek_harness`
- `go test ./internal/server ./internal/reqlog ./internal/metrics -run 'AgentKind|Classify|Profile'` 三个包全 PASS
  （确认词表扩展没破坏 `profile.go` 的桶聚合与 `metrics.Tokens` 的维度上限）
- `gofmt` 已格式化；全量 `go test ./...` 与 `scripts/pre-commit.ps1 -Fast` 见提交前结果

## 怎么回滚

删 `AgentKindDeepSeekHarness` 常量、switch 里那一支 case、测试表里 3 条用例、REQ 文档那一行。四处，无状态。

## 注意

分类结果仍是 **inference**（UA 可伪造），与既有词表同等语义，不因新增值而升级为事实。
