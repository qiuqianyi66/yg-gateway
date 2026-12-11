# feat-free-quota-gate — F17 免费额度硬闸 + FreeSpec 补字段

- 日期：2026-12-11
- 类型：行为变更（provider 出站前本地拒绝）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F17

## 改了什么

1. `internal/provider/provider.go` — `FreeLimits` 补 `daily_tokens`（tpd），`FreeSpec`
   补 `requires_card`。tpd 目前只做数据（逐请求 token 累计留给 usage 下一刀），
   不假装已硬判。
2. `cmd/server/config.go` — `providers[].free` 显式覆盖；未给时继承 preset.Free
   （`inheritPresetFree`，凭证永不从 preset 继承）。
3. `cmd/server/provider_wiring.go` — `providerFreeRuntime` 把指针收窄成运行期整数，
   nil → 0 = 未知/不限（不把「不知道」写成「不能用」）。
4. `internal/server/providerquota.go`（新）— 按 provider 记 rpm/rpd：日切本地 00:00、
   分钟窗 60s；超限返回 reason + 到日切/下一分钟的 Retry-After。
5. `internal/server/chatrun.go` — provider 出站前过闸（在 F8 通道闸之后）：
   超限本地 429、0 出站，错误文案带 `realm=local_quota`，不罚账号、不冷却 provider。
6. `internal/server/providerfail.go` — 新增 `pfLocalQuota`（String=`local_quota`），
   加入「不罚账号」集合。
7. `internal/server/models_handler.go` — F10 的目录暴露口径落地一半：provider 模型
   带 `reset_kind`（已知才写）、`free=true`（仅形态 A 永久免费）、`requires_card=true`；
   其余省略 = 未知。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| rpd=200 第 201 次拒绝 | `go test ./internal/server -run TestProviderQuotaDailyLimit` | ok |
| rpm 分钟窗 | `TestProviderQuotaRPMLimit` | ok |
| 未知额度放行 | `TestProviderQuotaUnknownPasses` | ok |
| provider 隔离 | `TestProviderQuotaIsolatedPerProvider` | ok |
| preset 继承 / 显式覆盖 | `go test ./cmd/server -run 'ProviderFree\|PresetFree\|ExplicitFree'` | ok |
| 全量门禁 | `scripts/pre-commit.ps1` | 见提交说明 |

## 明确没做

- tpd 不硬判：需要逐请求 token 累计与归因，等 usage 记账统一后再开。
- 计数不持久化（重启清零）；多实例各算各的。
- 429 响应不回 `X-YG-Remaining-*`（F12 的治理面另做）。

## 怎么回滚

删除 `providers[].free` 或 `git revert`；无数据迁移。硬闸只在 provider 分支生效，
codebuddy 主链路零影响。
