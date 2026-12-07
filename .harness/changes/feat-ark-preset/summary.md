# feat-ark-preset — 火山方舟（豆包）接入糖

- 日期：2026-12-03
- 关联：`internal/provider/provider.go` 的 `Presets` 表

## 改了什么

补 `ark` preset，让接入方舟只需 `preset + api_key`：

```json
{"preset":"ark","api_key":"<ARK_API_KEY>","enabled":true}
```

- `ID=ark` / `Kind=ark` / `Quota=metered`（方舟是按量/订阅，不是积分批次）
- `BaseURL=https://ark.cn-beijing.volces.com/api/v3`（**按量入口**）
- `Models` 默认 4 个：`doubao-seed-evolving` / `doubao-seed-2-1-pro-260915` / `doubao-seed-2-0-lite-260428` / `doubao-seed-2-0-mini-260428`
- `Notes` 写明 Coding Plan 差异

**关键坑（官方文档原文依据）**：Coding Plan 订阅用户必须把 `base_url` 覆盖为
`https://ark.cn-beijing.volces.com/api/coding/v3`；官方明确「请勿使用 /api/v3，
接入会产生额外费用」。preset 默认按量入口，订阅用户显式覆盖（显式字段优先）。

不做的事：不内置凭证（凭证永不进 preset）、不猜方舟新客赠额（`Free` 留 nil，四态纪律：
未知就是未知）。

## 怎么验证

- `internal/provider/provider_ark_test.go` 2 个：preset 契约（kind/quota/base_url/notes）+ 副本隔离
- `cmd/server/config_provider_test.go` 新增 2 个：preset 展开（只写 preset+api_key 即通过校验）/ Coding Plan 显式覆盖 base_url 优先
- `go test ./...` 全绿；`scripts/pre-commit.ps1 -Fast` 全过（50 个改动文件）
- 部署 `ark-preset` exit=0，hash `F463F5FF04EBD044`

## 怎么回滚

`git checkout -- internal/provider/provider.go`，删两个测试文件，重新部署。

## 未做 / 明确不做

- 未做方舟余额查询端点（`Balance` 仍静态 -1 = unknown）
- 未做方舟专用错误映射（走标准 OpenAI 兼容错误路径）
- preset 的模型名单会随方舟下线漂移，用前必须重拉 `/v1/models` 核对
