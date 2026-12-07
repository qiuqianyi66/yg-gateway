# feat-provider-multi-key — F9 providers[].api_keys[] 轮询

- 日期：2026-12-07
- 类型：行为变更（provider 出站凭证选择）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F9（依赖 F8 已完成）

## 改了什么

1. `cmd/server/config.go` — `providers[].api_keys[]`：空项过滤、去重；与 `api_key`
   并存 fail fast（"只能二选一"）；`normalizeProviderAPIKeys` 统一归一。
2. `cmd/server/provider_wiring.go` — 端点装配带 `APIKeys`；仅多 key 配置时虚拟账号
   不带 `APIKey`（避免账号级 key 优先把轮询锁死在第一把）。
3. `internal/server/providerkeys.go`（新）— `providerKeyRing`：round-robin 选 key；
   401/403 的 key 冷却 30min；`noteOK` 清冷却；全部冷却 → `ok=false`（本地拒绝、0 出站）。
4. `internal/server/handler_provider.go` — 出站凭证：账号级 key 优先；否则多 key 环选；
   轮询 key 的 401/403 降级为 `pfClient`（冷却该 key，不罚账号）；成功 `noteOK`。
5. 测试：`providerkeys_test.go`（轮询/冷却/过期/全冷却/401 换 key 端到端）、
   `provider_keys_config_test.go`（去重、互斥）。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 轮询与冷却 | `go test ./internal/server -run 'TestProviderKeyRing\|TestServeProviderCompat.*Keys'` | ok |
| 401 → 换下一把 | `TestServeProviderCompatRotatesOn401` | k1 401 后第二次用 k2 |
| **牙齿**（pick 忽略冷却） | 同上 | FAIL ×2，恢复后全绿 |
| 配置归一 | `go test ./cmd/server -run TestNormalizeProvidersAPIKey` | ok |
| 全量门禁 | `scripts/pre-commit.ps1` | 通过 |

## 明确没做

- 429 不冷却单把 key（额度窗按出口 IP 计，属 F8 provider 闸；key 级 429 语义未观测）。
- 面板不展示每把 key 的冷却状态（无 metric，只有 `[provider] 本地拒绝` 日志）。
- key 轮询不持久化（重启回到第一把）。

## 怎么回滚

删掉 `api_keys` 配置即回单 key 行为；彻底回滚 `git revert` 本提交。无数据迁移。
