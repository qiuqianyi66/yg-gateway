# feat-auto-route — `model=auto` 确定性路由

## 改了什么

DSH 等客户端可以把模型名写成 `auto` / `cn:auto`，由网关选真实模型，而不是让客户端写死（写死后换模型要改客户端配置）。

新增 `internal/server/autoroute.go`：

- `AutoModel = "auto"` 哨兵名
- `pickAutoModel(view, declaredTools)` **只有一条规则**：messages 原始字节 > 3 MiB → `glm-5.3`，其余一律 `deepseek-v4.1-flash`
- `contextBytes` 用 messages 原始 JSON 字节做体积代理，零解码成本
- `declaredTools` 保留在签名里但不参与决策（见下）

`internal/server/chatflow.go`：`resolveModel` 之后插 8 行，命中 `auto` 则替换 `bareModel` 并回写 `modelStr` / `p.modelStr`。指定了模型名的请求一个字都不改。

**`/v1/models` 不暴露 `auto`**：条目没有真实 `context_length` / `max_output_tokens`，客户端拿它算 token 预算会出错；同时会破坏既有目录断言（`TestModelsDynamic` 等 3 条）。`auto` 定位为**纯隐式别名**——知道就能用，不进目录。

## 规则为什么从四条砍到一条（2026-12-02 修正）

初版有四条规则（工具密集型 → glm-5.3、代码块 → flash、长上下文 > 120 KB → glm-5.3、默认 → flash）。用 DSH 真机流量一验，**两条是错的**：

| 规则 | 初版 | 问题 |
|---|---|---|
| 工具数 ≥ 3 → `glm-5.3` | 有 | DSH 是 coding agent，必然声明 3+ tools。这条等于把最贵档位设成 DSH 的默认档，成本 ×6.3（0.69 vs 0.11 倍率），而矩阵显示 `deepseek-v4.1-flash` 在 10/10 任务上和 `glm-5.3` 同样满分 |
| 代码块 → `flash` | 有 | 退化成默认值，没有区分度，纯冗余 |
| 长上下文 > 120 KB → `glm-5.3` | 有 | 120 KB ≈ 4 万 token。DSH 实测 `est_prompt_tokens` P50 = **431,951**、P99 = 548,165，**100% 的 DSH 请求都超过 120 KB**，全部被切到 glm-5.3 |
| 默认 → `flash` | 有 | 保留，且升级为唯一默认 |

修正依据（`D:\yg-gateway\data\request-logs\` 里 `requests-2026-11-30.jsonl` + `requests-2026-12-01.jsonl`，UA = `deepseek-harness/0.2.2-rc.5`，共 937 条）：

- 模型分布：`cn:deepseek-v4.1-flash` **905 条（96.6%）**、`cn:hy4-preview` 30 条
- 成功率 84.4%（success 791 / http_error 136 / interrupted 10）
- 耗时 P50 = 12.8s、P90 = 23.5s、P99 = 114.9s
- `est_prompt_tokens` P50 = 431,951、P90 = 517,482、P99 = 548,165
- 上游 `usage` 账本（`usage.wal.jsonl`）cache-hit 率 P50 = **99%**，说明重复上下文基本走缓存，长上下文不等于高成本

**结论**：`deepseek-v4.1-flash` 在 43 万 token 上下文的真实 coding agent 流量上扛住了 84.4%，没有任何证据表明它需要升级。3 MiB 阈值（≈ P99 的 2 倍余量）只拦真正失控膨胀的历史。

## 为什么是规则而不是学习型路由

arXiv 2608.14641（四路由器 × 四 benchmark × 290 冻结任务）实测：三个开源路由器输出近恒定档位，「固定中档」在三个 benchmark 上与最好的路由器打平，检测不到任务级显著优势。收益来自**选对档位**，不是逐请求猜难度。所以这里只做一条静态规则，可解释、可测、零额外延迟。

矩阵依据：`docs/research/m1/m1-round18-model-matrix-2026-12-02.md`（17 模型 × 10 任务）。`deepseek-v4.1-flash` 是唯一「满分 + 最便宜」的组合（10/10 @ 0.87 credits）；T6（写可 apply 的 diff）是分水岭，17 个里只有 3 个能过，flash 在内。

## 怎么验证

- `go test ./internal/server -run "Auto|Pick" -count=1 -v` —— 全 PASS
  - 工具 3 个 / 4 个 → 仍是 `flash`（修正项）
  - 代码块 → `flash`
  - 普通请求 → `flash`
  - 超过 3 MiB → `glm-5.3`
  - 边界：远小于阈值留默认档
  - 哨兵名锁死 `"auto"`
- **链路级断言** `autoroute_e2e_test.go`：假上游 `roundTripFunc` 捕获请求体 `model` 字段
  - `cn:auto` + 3 个 tool → 上游实际收到 `deepseek-v4.1-flash`
  - `cn:auto` + 超 3 MiB 内容 → 上游实际收到 `glm-5.3`
  - 裸 `auto` → 同样生效
  - 显式 `cn:glm-5.4` → 上游仍是 `glm-5.4`（不劫持）
- `go test ./...` 29 ok / 3 no_test / 0 fail；`gofmt -l ./cmd ./internal` 无输出；`go vet ./...` 干净
- `TestAutoLongContextThreshold` 专门钉住阈值必须 > DSH P99 折算值（1.4 MiB），防止有人把它调回小值

## 怎么回滚

删 `internal/server/autoroute.go`、`autoroute_test.go`、`autoroute_e2e_test.go`，撤 `chatflow.go` 的 auto 分支，共 2 处、约 15 行。无状态、无配置、无数据迁移。

## 生效前提

客户端必须把模型名改成 `auto` 或 `cn:auto`。DSH 当前硬编码 `cn:deepseek-v4.1-flash`（905/937 条），要用上 auto 需要 DSH 侧改配置——**这是跨团队配置项，不在网关侧**。

网关侧的价值：以后矩阵数据更新、或某个模型被限流/下线，改网关一处即可全量切换，不用动 DSH。

## 与上游原生 `auto` 的关系（2026-12-02 真实调用发现）

**`auto` 不是网关新造的哨兵——上游本来就认识它。**

生产旧版（12-01 11:51 构建，不含本改动）真实调用 `model=cn:auto`：

```
耗时 2582ms · content=收到 · usage prompt=218/completion=3
上游回传 model = glm-5.3-flash
```

即：网关把 `auto` 原样发给上游，**上游按自己的策略选了 `glm-5.3-flash`** 并回传真实模型名。

所以本改动的语义必须说清：**不是给上游加别名，是用网关的确定性规则覆盖上游的选择。**

为什么仍然要做：

| | 上游 auto（本次观测） | 网关 auto |
|---|---|---|
| 选择 | `glm-5.3-flash` | `deepseek-v4.1-flash` |
| 矩阵得分 | 8/10 @ 0.16 | **10/10 @ 0.87**（倍率 0.11） |
| 可解释 | 策略未知（**unknown**） | 一条规则，代码可读 |
| 是否会选到当前号不可用的模型 | 可能（选到就 11102） | 不选，规则里都是全池可用的模型 |

也就是说：网关值的不是「比上游更聪明」，而是**选择可预测、可审计，且不会选到被负缓存封死的模型**。

**未验证**：上游 auto 的选择策略（是否看负载/上下文/历史）完全未知，本次只有一次观测。若以后发现上游 auto 的实时调度能力显著更强，应重新评估是否让位。

## 未做（明确的 unknown）

- **`deepseek-v4.1-flash` 的真实上下文窗口未知**。`/v1/models` 曾返回空（`{"data":[],"object":"list"}`），拿不到 `context_length`。43 万 token 请求成功率 84.4% 说明上游至少接受 43 万，但上限在哪不知道。这直接影响 3 MiB 阈值是否偏保守。
- **43 万 token 是否被上游静默截断未验证**。`est_vs_upstream` 校准（`/status` 20 条样本，中位 0.39、长请求趋近 1.0）说明 est 在长请求上不虚高，但没有直接证据表明上游消费了全部 43 万。若上游截断，这是「答得不贴合」的根因——但需要上游侧证据，网关侧无法判定。
