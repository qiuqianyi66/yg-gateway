# feat-agent-trigger-channel — opsagent 事件驱动 + 回写出口

- 日期：2026-12-02（初版）/ 2026-12-03（三轮算法迭代 + 生产落地）
- 关联：`docs/research/super-agent-adoption-plan.md` Stage 1/2/3、`docs/adr/ADR-029-agentops-runtime.md`

## 改了什么

把运维 agent 从「600 秒定时巡检 + 只写日志」改成「事件可触发 + 结果回写」。

1. **Stage 1 事件源** `internal/opsagent/trigger.go`（新）
   - `TriggerKind`：`schedule` / `model_blocked` / `credit_low` / `manual`
   - 去抖：同 Kind 5 分钟内只接一次；幂等：同 ID 不重跑；`seen` 超 256 条按两倍窗口清理
   - `Runtime.Inject` 非阻塞：队列（容量 8）满时丢弃并记日志，绝不等待
   - `Prompt()` 按 Kind 生成提示词；`model_blocked` 明确要求先查 gateway_status / recent_errors，并区分 6004（限流可恢复）与 11102（该号无此模型）
2. **Stage 2 回写** `internal/opsagent/channel.go`（新）
   - `Channel` 接口 + `LogChannel` 默认实现（行为与改造前一致）
   - `ShouldEmit()`：成功且正文为空不发（注意力纪律）；失败一律发
   - `emit` 10 秒超时，发送失败只记日志、不改 turn 结果
3. **Stage 3 注意力纪律** `runtime_loop.go` 的 `defaultRuntimePrompt` 追加三条：只在有结论时说话 / 一次只问一个具体问题 / 按影响停
4. **接线**
   - `internal/server/handler.go`：`Config.OnModelBlocked func(model, detail string)`（server 不 import opsagent，守边界）
   - `internal/server/chatflow.go`：两处触发——单次 11102（`ErrModelBlocked` 分支，`scope=single`）与全池冷却（`modelBlock.Blocked`，`scope=pool`）；去抖在 Trigger 层
   - `cmd/server/main_http_runtime.go`：注入 `opsModelBlockedHook(d.opsRuntime)`
   - `cmd/server/opsagent_runtime.go`：`SetChannel(LogChannel{})` + `opsModelBlockedHook`（runtime 为 nil 时返回 nil）+ `opsRuntimePrompt` 补三条注意力纪律
5. **自调用 key 修复** `cmd/server/opsagent_model.go`
   - 顶层 `api_key` 清空后（2026-12-02 改成双 realm key），agent 调自己模型 401
   - 新增 `internalAPIKey`：顶层优先，否则从 `api_keys` 挑 realm=cn（跳过 disabled/global/models 白名单不匹配）
   - 新增 `modelAllowed`：支持 `glm-*` 通配，同时比对 `cn:glm-5.3` 与裸名

6. **核心算法三轮迭代（2026-12-03）** `internal/opsagent/trigger.go`
   - **第 1 轮 按 Scope 去抖**：`lastByKind map[TriggerKind]` → `lastByKey map[string]`，`debounceKey()` = `Kind|Scope`（Scope 空退化为 Kind）。修复真实吞事件缺陷：模型 A 的 11102 触发后 5 分钟内，模型 B 的故障被静默丢弃。hook 注入时 `Scope: model`。
   - **第 2 轮 按 Kind 取窗口 + 指数放大 + 合并计数**：`baseWindowFor`（manual 30s / credit_low 30min / 其他 5min）、`maxWindowFor`（manual 不放大，其他封顶 60min）、`windowFor` = base × 2^(n-1)；`strikeByKey` 连续触发计数，间隔超 2 倍窗口视为恢复归零；`pendingCount` 记录窗口内被丢事件数，下次触发通过 `mergeTriggerCount` 注入 `merged_dropped`，让模型能区分偶发与被挡 8 次。
   - **第 3 轮 人工触发独立队列**：主队列（容量 8）被故障风暴占满时人工"立刻诊断"会被丢。`urgentQueue`（容量 4）专收 `TriggerManual`，`Runtime.Run` select 新增该分支。

7. **空结论缺陷修复（2026-12-03）** `internal/opsagent/runtime_loop.go`
   - 真实缺陷：turn 判定 success 但 `content_len=0`，`ShouldEmit()` 按"成功且空正文不发"把诊断静默吞掉，用户什么都看不到
   - `runStep`：空正文且无工具调用 → 判 `RuntimeOutcomeError`（"模型返回空结论"）；前面步骤已有结论时仍算 success
   - 根因是 `max_tokens=1024` 被 reasoning 吃光（冒烟实测 `content 0 / reasoning 69 / finish_reason=length`）；生产 `agent.max_tokens` 提到 2048
   - 同步更新 `TestTurnSkipsEmptySuccessMessage` → `TestTurnEmptyConclusionEmitsError`（旧测试断言与新语义冲突）

8. **第 5 轮 同族事件聚合（2026-12-03）** `trigger.go` + `runtime_agent.go`
   - 真实场景：一次上游故障会让多个模型同时报 11102，原先每个模型各起一轮、各说一遍同样结论
   - `triggerState.lastSeenByKey`：每次收到事件都记录（**含被去抖丢弃的**），与只在触发时更新的 `lastByKey` 分开
   - `siblings(kind, scope, within=5min, limit=8)`：返回窗口内同 Kind 其他 Scope，排序去重
   - `runOneTrigger` 拼 prompt：`同一时段另有这些模型也报了同样事件（已去抖合并，不要逐个重复诊断）：a、b`

9. **第 6 轮 Normalize ID 含 Scope（2026-12-03）** `trigger.go`
   - 真实缺陷（测试暴露）：`Normalize` 的 ID 只含 Kind（`model_blocked@时间戳`），同一秒内模型 A 与模型 B 的事件 ID 相同 → 第二个被 `seen` 幂等逻辑误判成重复丢掉
   - 修复：ID 改用 `debounceKey()`（`model_blocked|模型名@时间戳`）
   - 连带修正 `cmd/server/opsagent_trigger_wiring_test.go`：原断言"同 Kind 就去抖"是旧语义，改为同 Scope 去抖 + 不同 Scope 不去抖

## 怎么验证

**真实端到端（2026-12-02 21:46，测试实例 7864）**：

1. 复制生产配置到 `D:\yg-gateway-test`，端口 7864，`agent.model=cn:hy4flash-free`（免费），schedule 全关
2. 打 `POST /v1/chat/completions` 用模型 `nonexistent-model-xyz` → 400 `model_unavailable`
3. 日志依次出现：
   - `[opsagent-runtime] 事件触发 turn：kind=model_blocked id=model_blocked@20261202T134602`
   - `[opsagent-channel] turn=1 outcome=success **结论**：该事件是账号无此模型（11102），不是暂时限流（6004）...`
   - `[opsagent-runtime] 事件 turn=1 outcome=success steps=3 tools=3`
4. 会话文件 `ops-20261202-214554-d73c24.jsonl`：19 条事件、9.9 KB、3 步 3 工具
5. agent 输出四段（结论/证据/风险/建议），符合注意力纪律；`gateway_status` 返回 healthy=4/total=4/cooling=0

**门禁**：

- `go build ./...` / `go vet ./...` exit 0
- `go test ./...` 30 包全绿
- 新增测试 25 个：trigger 6 / channel 7 / prune 2 / runtime_trigger 4 / chatflow_modelblocked 2 / wiring 3 / model_key 2（含 7 子用例）
- `gofmt -l ./cmd ./internal` 无输出
- `scripts/check-boundaries.ps1`：新增 `ctxmap` 叶子包白名单
- `scripts/check-depth.ps1`：opsagent 覆盖率 95.6%（与基线持平）
- `scripts/pre-commit.ps1` 全过（含全量测试）

**三轮算法迭代测试（2026-12-03）**：

- 新增 `trigger_debounce_test.go` 7 个：PerScope / ExponentialBackoff / ResetAfterLongGap / KeyFormat / CapAtMax / WindowPerKind / ManualNotBlockedByModelEvents / PendingCountMerged
- 新增 `trigger_urgent_test.go` 2 个：ManualBypassesFullQueue / UrgentQueueCapacity
- 新增 `runtime_empty_test.go` 2 个：EmptyConclusionIsError / EmptyLastStepKeepsPriorConclusion
- 新增 `trigger_sibling_test.go` 6 个：NormalizeIDIncludesScope / CollectsOtherScopes / IgnoresStale / SeesDebouncedEvents / RespectsLimit / IgnoresOtherKinds
- 新增 `trigger_sibling_e2e_test.go` 2 个：CarriesSiblings（真实 Inject → runOneTrigger，断言 prompt 含 `model-a` 与"不要逐个重复诊断"）/ NoSiblingsSingle
- `go test ./internal/opsagent/` 全绿（11.3s）

**生产真实验证（2026-12-03 20:32，7863）**：

1. 部署 `agent-empty-conclusion`（exit=0，冒烟指定可用模型 `cn:hy4std`）
2. 打 3 次 `cn:hy4-preview-f` → 全部 400 `model_unavailable`（上游 11102，`scope=pool, count=2`）
3. 日志完整链路：
   - `20:32:59 事件注入 model=hy4-preview-f ok=true`
   - `20:32:59 事件触发 turn：kind=model_blocked id=model_blocked@20261203T123259`
   - `20:33:01 / 20:33:03 事件注入 ok=false`（去抖正确生效）
   - `20:33:15 [opsagent-channel] turn=1 outcome=success ## 结论 判定为 11102...## 证据 - gateway_status: total 4, healthy 2`
   - `20:33:15 事件 turn=1 outcome=success steps=2 tools=2`
4. 结论含判定 + 证据 + 风险分级（P1/P2），16 秒完成，**不再是空结论**
5. 门禁 `scripts/pre-commit.ps1 -Fast` 全过

**第 5/6 轮生产验证（2026-12-03 20:53，7863）**：

1. 部署 `agent-sibling-events`（exit=0，hash `296FF86C56235A64`）
2. 打 `cn:hy4-preview-f` → 400 `model_unavailable`，日志 ID 变为 `model_blocked|hy4-preview-f@20261203T125329`（**ID 含 Scope 生效**）
3. turn 结论：判定 11102 非 6004，`gateway_status total=4 healthy=4 cooling=0`，`recent_errors matched=3` 并声明覆盖边界（"未匹配不等于全仓无此错误"），风险分级 + 只读建议
4. 同族事件的真实链路由 `TestRunOneTriggerCarriesSiblings` 覆盖（日志 `事件 turn 携带同族事件 1 个：model-a`）；生产侧当前只有 `hy4-preview-f` 一个是坏模型，无法用双坏模型实测，已明确标注
5. 生产 exe hash 与工作区构建一致（`296FF86C56235A64`）

## 怎么回滚

改动全部是新增文件 + 小段接线，回滚只需：

```powershell
git checkout -- internal/server/handler.go internal/server/chatflow.go cmd/server/main_http_runtime.go cmd/server/opsagent_runtime.go internal/opsagent/runtime_loop.go internal/opsagent/runtime_agent.go
Remove-Item internal/opsagent/trigger.go,internal/opsagent/channel.go
```

未部署前不影响生产；部署后回滚按 `scripts/deploy-prod.ps1` 的备份路径恢复。

## 未做 / 明确不做

- Channel 目前只接 `LogChannel`；接 `alerting.Notifier` 需另行确认（adoption-plan 提到可复用，不新增依赖）
- `credit_low` 与 `manual` 目前没有实际产生点（面板按钮未接）；三轮迭代已为 manual 备好独立队列，只差点入口
- 不做上下文压缩（DSH 已有 pruner；ACON 需训练；盲目压缩盈亏平衡窗口极窄）
- 部署冒烟默认自动选模型会踩到 `cn:hy4-preview-f`（上游真实 11102）导致 exit=3；目前靠 `-SmokeModel` 显式指定规避，未改脚本默认策略
