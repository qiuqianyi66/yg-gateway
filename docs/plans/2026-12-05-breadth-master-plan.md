# MASTER PLAN — 广度与"多渠道额度"全量规划（门 1 汇总，2026-12-05）

> 本文件是三份子计划的**唯一索引与排期表**，不新增需求，只做合并、排序、收敛决策。
> 子计划（GWT 全文在此，不重复抄）：
> - `2026-12-05-breadth-competitive-analysis.md`（F1–F7 协议面 + 缓存）
> - `2026-12-05-breadth-round2.md`（F8–F12、F14–F17 机制）
> - `2026-12-05-web-session-lane.md`（F13 凭证类型）
>
> **零代码。门 1 产物，待批。**

## 0. 一句话

你要的"白嫖各国产 agent 积分"= **F18 旁挂（纯配置，4h 就见效）**；
你要的"广度加强"= 协议面 F1–F3 + 工程机制 F8/F10/F14/F15。
其余项是配菜，按排期排队，不插队。

## 1. 上下文盘点（确认没漏）

| 你提过的 | 落在哪 | 状态 |
|---|---|---|
| 竞品四类（免费聚合 / 目录 / 逆向账号池 / dsh 插件） | round2 §1 判词表 | 已判 |
| gpt4free 照搬 | web-session-lane §1（GPLv3 阻断 + R8） | 已否 |
| freellm 目录 + OFM 十渠道 | round2 §3.5（F14–F17 + 不借清单） | 已析 |
| 十个国产 agent 渠道 | 本轮 F18（旁挂） | 新增 |
| 之前三轮的 F1–F17 | 本文件 §3 总表 | 已合并 |
| 你已有的 auto / FreeSpec / probe / 幂等 / 工具计数 | 本文件 §2 | 标"勿重做" |

## 2. 现状基线（勿重做，改前先 grep）

- `model=auto` 定档路由（`internal/server/autoroute.go`）
- `FreeSpec` reset 形态建模（`internal/provider/provider.go:57-134`）
- 探测账本 ProbeFile + 面板 `model_probes`（离线文件，无定时器）
- `Idempotency-Key`（非流式、60s）、`tool_calls_total`、能力预检 `capability_mismatch`
- 账号级 402/429 冷却 + half-open、fallback 级联、多 Key 治理（models/realm/rpm/月配额/CIDR）
- Prometheus `/metrics`、`/status` P50–P99、CSV 用量导出、面板 39 个鉴权 API

## 3. 全量功能点（F1–F18）

成本单位 = 4h 块。依赖列只写硬依赖。

| # | 功能 | 成本 | 依赖 | 一句话验收 |
|---|---|---|---|---|
| **F18** | 十渠道旁挂接入（providers/fallback 指外部本地网关） | 1 | — | 每个渠道一条 provider，`/v1/models` 出现其模型，`realm` 分开归因，断一个渠道不影响池 |
| **F14** | 出站前 `tool_result` 压缩 | 2 | — | 40KB diff 降 ≥60% 字节且 3 条任务仍答对；报错/过小/变大的原样放行 |
| **F15** | 判定矩阵 + 免费道独立冷却 | 1 | — | 429 无 Retry-After → 6h 本地拒绝 0 出站；500 不判死；404 判死 |
| **F17** | `FreeSpec` 补 rpm/rpd/tpd + requires_card | 1 | — | `rpd=200` 第 201 次网关侧 429，归因 `realm=local_quota` |
| **F10** | 免费车道定时体检 + `/v1/models` 暴露 free/reset_kind | 2 | F17 | `free` 三值；体检计入 `realm=probe` 不污染选号 |
| **F8** | provider/fallback 健康状态机 | 1 | — | 连 3 次 5xx 进冷却，到期 half-open 放 1 次 |
| **F9** | `providers[].api_keys[]` 轮询 | 1 | F8 | 3 key 轮转；401 的进冷却；双字段并存 fail fast |
| **F6** | `GET /v1/models/{id}` | 0.5 | — | 存在 200，不存在 404 `model_not_found` |
| **F1** | Gemini `GET /v1beta/models` | 1 | — | 与 `/v1/models` 集合一致；401 用 Gemini 错误形状 |
| **F2** | Gemini `:generateContent`（非流式） | 1 | F1 | 文本非空；usage 与 OpenAI 路径相等；未知模型 404 |
| **F3** | Gemini `:streamGenerateContent` | 1 | F1 | SSE 首块含 role、末块 finishReason；中断 5s 内释放 |
| **F4** | 缓存影子统计（不改响应） | 1 | — | 出 `yg_cache_hit_potential_total`，响应字节不变 |
| **F5** | 精确响应缓存 | 2 | F4 ≥15% | 二次命中带 `X-YG-Cache: hit` 且账号计数不增 |
| **F12** | agent 治理面（credits / 剩余头 / 单次回查） | 1.5 | reqlog id | 无配额不带 `X-YG-Remaining-Tokens`；回查 404 不返空对象 |
| **F11** | 客户端配置片段中心 | 1 | — | 6 份片段可粘贴、不落明文、带二维码 |
| **F13** | `auth_kind=oauth_file`（读你自己本地凭证） | 2 | F8 | 凭证过期 → 统一冷却；**仓库内零站点常量** |
| **F16** | `combo:<name>` 命名降级链 | 1 | F8 | `/v1/models` 可见；全链失败返最后错误原文 |
| **F7** | provider `kind=anthropic` | 1 | F1–F3 | 池空时 `/v1/messages` 按 Anthropic 协议转发，事件序完整 |

合计 ≈ **22 个 4h 块 ≈ 88h**（不含评审/部署）。

## 4. 排期（按你的真实目标排序，不按我方便）

| 阶段 | 内容 | 交付物 | 为什么这个顺序 |
|---|---|---|---|
| D1 | **F18** 前期工作已完成（手册 + 只读体检脚本），**等渠道网关起来**后填配置 | 十个 provider 条目 + 冒烟报告 | 纯配置，今天就能开始用额度 |
| D2 | **F14**（MVP） | 压缩开关 + 节省率报告 | 直接降积分消耗，养号第一 |
| D3 | **F15 + F17** | 冷却矩阵 + 配额字段 | 十渠道上线后必有 429，先有刹车 |
| D4 | **F10** | 定时体检 + `/v1/models` 真值 | 让"今天哪家用哪个模型"有据 |
| D5 | **F8 + F9** | provider 熔断 + 多 key | 渠道多了才需要 |
| D6 | **F6 + F1 + F2 + F3** | Gemini 三件 + 模型详情 | 扩客户端，独立于上面 |
| D7 | **F4** → 看数 →（≥15%）**F5** | 缓存影子报告 / 缓存 | 无条件先量化 |
| D8 | **F12 + F11** | 治理面 + 片段中心 | agent 自助预算、拉新 |
| D9 | **F13 + F16 + F7** | 凭证类型 + combo + anthropic 上游 | 依赖前序稳定后再动 |

**每阶段结束必须停**：门 2（编码 ≤40% 分批验证）→ 门 3（测试有牙齿）→ 门 4（6 维评审）→ 门 5（`deploy-prod.ps1` 或只本机验证）。

## 5. 施工纪律（照仓库既有规矩，不另立）

1. 动手前读 `.harness/LESSONS.md`，命中的条目读正文。
2. 每个 F 一个 `.harness/changes/<feat>/summary.md`；行为/契约变更另配 `docs/prd/REQ-*.md`。
3. 提交前 `powershell -NoProfile -File scripts/pre-commit.ps1`（go test / vet / gofmt / boundaries / depth 全绿）。
4. 生产换版只走 `scripts/deploy-prod.ps1`，不手工分步；退出码 1/2/3/4 按 README 语义读。
5. 新增端点必带：`withAuth` + CORS + notfound 断言 + 无 token 401 测试。
6. 只读端点入限流；新增 header 不得含 UID 明文（R2）。

## 6. 承重墙 / 红线 / 不做

**承重墙（触及即声明，默认不改）**：`internal/pool` 选号与冷却、`internal/upstream` 报文、`internal/httpauth`、`internal/usage` 归因、`panel.api()` 注册期鉴权。

**红线（零违反）**
- R8：`wb2api-<ms>` / `chatcmpl-wb2api` / 三段式 UA 不动；F1–F3 只在转换层新增文件。
- 依赖：不引 Google/Anthropic SDK，直接依赖保持个位数。
- F10 的 `free` 必须三值，失败一律 `unknown`，禁止 `!free` 判否。
- F14 只改 body 内容，不碰协议字段。

**明确不做（评估过，别再问）**
计费/充值/兑换码/用户系统；图片/音频/视频端点；语义缓存；OTEL 全套；面板 i18n；
gpt4free 式逆向与指纹伪装（`traceparent`/`b3`/UA 对齐）；channel-pack/WASM 插件市场；
公共 300 端点目录本体；批量注册、设备指纹轮换、账号买卖（**这是账号供给问题，不是网关问题**）。

## 7. 必须你拍板的 4 条（其余按推荐自动执行）

| # | 问题 | 推荐 |
|---|---|---|
| A | D1 的十个渠道，用哪些？先接几家 | **先接 3 家**（额度最大、续期最省事的），跑两周再扩 |
| B | F14 压缩是否默认开 | **默认关**，先出节省率报告再改默认值 |
| C | 十渠道是"旁挂"还是"写进 YG" | **旁挂**（进程边界；崩了不拖垮养号主链路） |
| D | 是否接受"F13 只做凭证容器，零内置站点适配器" | **必须接受**，否则就是重写一个 gpt4free |

## 8. 审批门

📋 汇总计划已存 `docs/plans/2026-12-05-breadth-master-plan.md`（含 22 个 4h 块、9 个阶段）

1. ✅ 批准执行（从 D1 + D2 开始）
2. 📝 修改（指出改哪个 F / 哪个阶段 / 哪条 A–D）
3. ❌ 放弃

等待明确决策——「继续」≠ 批准。

## 9. 执行快照（2026-12-11，HEAD b565424，已上生产）

**已完成并有验收证据**

| F | 提交/文件 | 验收证据 |
|---|---|---|
| F14 | `53ac0c0` `toolcompact.go` | 41,033B → 6,312B（-84.6%）；3 条任务答对 |
| F15 | 判定矩阵第一版 | 429 窗口/5xx/404 分判；`pfLocalQuota` 追加 |
| F8 | `672bb61` `providerhealth.go` | 连 3 败熔断、half-open 单探 |
| F9 | `972e70a` `providerkeys.go` | 3 key 轮转、401 冷却 |
| F6 | `972e70a` `modelByID` | 已知 200 / 未知 404 |
| F17 | `b565424` `providerquota.go` | `rpd=200` 第 201 次本地 429（`realm=local_quota`），单测 4 条 |
| F1–F3 | `b565424` `gemini.go` | 生产 `GET /v1beta/models` 200（35 条）；`cn:hy4flash-free:generateContent` 200/STOP/“收到” |
| F4 | `b565424` `cacheshadow.go` | `/metrics` 已出 `yg_cache_requests_total` / `yg_cache_hit_potential_total` |
| F10（一半） | `b565424` `appendProviderModels` | provider 模型带 `reset_kind`/`free=true`(仅形态 A)/`requires_card`；缺失=未知 |

**仍未完成（不要读成“没有”，是没做）**

- **F10 定时体检**：无进程内定时器；`free` 的 true/false 还不能由体检两轮 ×0 推出。
- **F5**：被 F4 数据 ≥15% 门槛阻塞（当前生产样本 0 命中，见 `/metrics`）。
- **F7**：provider `kind=anthropic` 未实现（`provider.Kind` 仍只有 openai_compat / ark）。
- **F11**：无片段中心端点/UI（QR 编码器 `app_qr.js` 已在，可直接复用）。
- **F12**：`X-YG-Request-Id` 仅 `/v1/chat/completions` 有（复用 `X-Request-Id`）；`/v1/generations/{id}`、`/v1/credits` 未做。
- **F13 / F16 / F18**：未做；F18 仍等外部五个渠道的 key 或本地网关地址。

