# feat-agent-capability-precheck（Agent 网关 P1-2）

日期：2026-11-30　状态：代码与测试完成，**未提交、未部署**

## 改了什么

- **先修数据源的三值缺陷**（这是原计划没算到的前置）：`upstream.ModelInfo.SupportsToolCall`
  与 `dynModelEntry.SupportsTool` 此前都是 `bool`，`/v1/models` 只在 true 时 emit →
  「上游显式不支持」被吞成「未知」，按原契约写的预检**永远触发不了**。改为 `*bool`：
  `*true→true / *false→false / nil→字段省略`，与 `supports_images` / `supports_reasoning`
  同口径。
- 新增 `internal/server/capability.go`：请求带 `tools[]` 且目录**显式**
  `supports_tool_call=false` → `400 capability_mismatch`。
- 三值口径：字段缺失 / 目录未拉到 / 模型不在目录 → 一律放行（unknown ≠ 不支持）。
  数据源只用 `modelsCache` 的**已有快照**（TTL 10min），请求热路径不额外打上游探测。
- 预检位置：`chatCompletions` 阶段①之后、幂等窗口之前（不占账号名额、不打上游）。

## 怎么验证

- `internal/server/capability_test.go`（4 条）：
  - 显式 false + tools → 400 `capability_mismatch`；
  - 字段缺失 / 冷缓存 → 200（反向：用 `!field` 判否会把这些 400 掉）；
  - `applyModelInfoFields` 显式 false 落库、缺失仍省略；
  - 不带 tools[] 的请求不受影响（零误伤）。
- 存量断言未改仍绿：`handler_test.go:944`（true 透出）、`:972`（未下发不得编造）。
- 门禁：`go test ./...` 全绿；`go vet` 0；`gofmt -l` 空；`pre-commit -Fast` 11/11。

## 回滚

删 `internal/server/capability.go` 与测试，回退 `handler.go` 的 5 行预检、`models_handler.go`
的 emit 分支、`models_fetch.go` 两个字段类型与一处映射。无配置项、无迁移。

## 未覆盖

- 预检只在目录快照**已存在**时生效：冷启动期间 unknown 放行（宁可放过，不可误杀）。
- provider 端点没有能力元数据（`ProviderEndpoint` 无 capability 字段），它们的模型永远
  unknown；要支持需给 provider 配置加 `supports_tool_call` 三值字段（**方案变更，待批准**）。
- 只预检 tools；reasoning / image 能力的预检未做（同理依赖目录字段）。
