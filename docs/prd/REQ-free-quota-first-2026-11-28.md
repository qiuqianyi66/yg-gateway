# REQ: 免费额度一等公民（free-quota first）——产品重定位与需求分析（2026-11-28）

> 状态：**定位层已被 `REQ-station-v2-2026-11-28` 取代**；本文保留为"免费额度"这一层的实现契约
> （`quota=free`、`free{reset,rpm,tpm}`、`freeScore`、429 窗口、四态）。
> 对象：`config.providers[]`、`internal/provider`、`internal/pool/pick.go`、
> `internal/server/chatflow.go` 的 provider 错误映射、面板「免费额度」视图。
> 事实源：本仓代码实测（2026-11-28）＋ `Ebony-Vinyl/dsh-our-free-model` 源码与
> `docs/free-lane-wire.md`（2026-11-27 版）。

---

## 一、必要性：为什么现在"不行"

用户诉求一句话：**要的是免费额度本身，不是又一个备用上游。**

四处实测缺口（均可指到代码行）：

| # | 缺口 | 证据 | 后果 |
|---|---|---|---|
| 1 | 无 Key 的层接不进来 | `cmd/server/provider_wiring.go` `ensureProviderAccounts`：`!pc.Enabled \|\| strings.TrimSpace(pc.APIKey) == "" ... continue` | 免密公共池（OpenCode Zen / Kilo）永远拿不到账号 → 末端 `no_healthy_account` |
| 2 | 没有"免费额度"语义 | `internal/provider/provider.go` `QuotaKind` 只有 `credits / metered / window` | 「每日/每小时重置 + RPM/TPM」三件事一个都表达不了，免费层只能被当成 metered |
| 3 | 选号不看额度 | `internal/pool/pick.go` `pickNonCredits`：「顺序取第一个合格号」 | 单 Key 免费层 = 打到 429 为止；多层并存 = map 随机先撞墙，且撞了不复位 |
| 4 | 预设只有 1 家 | `provider.Presets` 仅 `cerebras` | 每接一家都要手写 `base_url / models / quota`，写错即"配置完整却不可用" |

**不做会怎样**：免费额度在产品里没有一个字节。对外仍是"CodeBuddy 养号 + 备用上游"，
用户要的那句"给我免费额度"无处落地。这不是配置问题，是供给模型缺了一层。

---

## 二、定位（重写）

**旧定位**：把 N 个 CodeBuddy 号养成一条 `/v1` 端点。

**新定位**：**把免费额度当成有到期时间的积分批次来管**——知道每层还剩多少、什么时候重置、
每分钟能打几次；先烧快到期/快重置的，撞墙就换层。

| 维度 | 结论 |
|---|---|
| 给谁 | 手上有多个免费额度的开发者：Cerebras / Groq / Cloudflare / OpenRouter `:free`，或 Kilo、OpenCode 这类公共池 |
| 凭什么选我们 | 同类只做"连得上"（客户端指纹）或"能转发"（one-api 系）；**没人做"额度不浪费"**：重置感知、RPM 预算、429 窗口、四态 provenance |
| 与 OFM 的分工 | 它 89k 的供给本质是**指纹逆向**（v1→v2→2.1.1，两个月四代）；我们做**同一批额度上的治理**。它上游改版即全渠道 429，我们改版只换参数 |
| 不破的红线 | 单二进制零依赖、零遥测、CodeBuddy 养号仍是主供给之一；免费层是**第二供给**，不替代 |

一句话对外表述（README 候选）：

> **免费额度优先的网关：先烧快重置的，撞墙就换层，绝不让一个 429 判定整层不可用。**

---

## 三、供给分层与取舍

| 层 | 供给 | 凭据 | 复刻成本 | 结论 |
|---|---|---|---|---|
| L1 合规免费层 | Cerebras（已有）、Groq、Cloudflare Workers AI、OpenRouter `:free` 等 | API Key | 低（preset + 配置） | **P0 做** |
| L2 免密公共池 | Kilo 公共网关（`isFree` 清单、`kilo-auto/free`） | 无 | 中（协议形状需实测） | **P1**，先跑一次探针再决定 |
| L3 指纹车道 | OpenCode Zen（`Bearer public` + 铸造 session + 13 个官方工具逐字） | 无 | 高（持续逆向） | **P2 外置**，默认关，单独立 REQ |

L3 的源码级事实（`src/upstream.js` + `docs/free-lane-wire.md`），决定"能不能抄、抄了养不养得起"：

- 端点：`https://opencode.ai/inference/openai/v1/chat/completions`（`/zen/v1` 已 403）。
- 身份：UA 必须整串 `opencode/latest/2.1.1/cli`；四个会话头同值（`x-opencode-session` /
  `-session-id` / `x-session-affinity` / `x-session-id`）；session 形状为
  `ses_` + `~(ms·0x1000+seq)` 的 12 位 hex + 14 位 base62，日期离窗（±400 天）重铸。
- 工具：13 个官方工具**逐字**注入（描述与 schema 一字不改，Windows 上 shell 描述为 powershell）；
  调用方同名工具必须改名成 `mcp_<hash>`（`clint_` 前缀直接 429）；描述里的 ASCII 空格换 NBSP 才过。
- 提示：官方 CLI base prompt + `<env>` + skills 必须带；缺了 429。
- 维护史：2026-10-13 v1 闸门 → 10-16 v2 → 10-28 官方提示闸门 → 10-31 换参考实现 →
  11-16/11-20/11-21/11-22 又四次修补。**两个月四代，每次都是真机 A/B。**
- 可行性：它自己记录「同出口同刻，同一份字节走 Go 客户端 200、走 curl/python 429」——
  说明 Go 实现可行，但**每次上游改版都要重做一遍**。

结论：L3 可以抄，但它是**订阅制的逆向维护成本**，不是一次性开发。因此不进主仓承诺，
做成"可选外置车道"，默认关、显式开启、错误文案标注"第三方车道，可能随时失效"。

---

## 四、契约（P0/P1 可实现部分）

1. **额度语义**：`QuotaKind` 增 `free`。`providers[].free = {reset: daily|hourly|rolling,
   rpm, tpm, daily_requests, notes}`；`notes` 写核对日期与官方限额口径。
2. **免密接入**：`kind: "keyless"` 只对白名单 preset 开放；`api_key` 允许为空；
   未知 `kind`/`preset` 即使 `enabled=false` 也 fail fast；`auths/` 账号仍优先于配置 Key。
3. **选路**：同一模型命中多个免费层时按 `freeScore` 排序——
   `重置更近` > `剩余额度估计更多` > `在途更少`；单层内部按 `lastUsed` 轮转
   （替换 `pickNonCredits` 的 map 随机首个）。`pickReason.Mode = "free"` 落盘。
4. **429 与窗口**：解析 `Retry-After`；无该头时按 `free.reset` 推定窗口；窗口内该层不被选中，
   请求降级到同模型其他层；全部打满时透传最后一层原文与 `Retry-After`。
   **不罚 CodeBuddy 号**（层失败不等于号不健康）。
5. **四态 provenance**：额度只能是 `observation`（响应头/用量回包）、`derivation`（本地计数推算）、
   `unknown`（从未观测）。面板显示 unknown，**禁止显示 0**、禁止用 `!field` 判否。
6. **可见性**：`/v1/models` 与面板「免费额度」页展示：层、模型、剩余（带态）、下次重置、
   当前 RPM/TPM 用量、最近一次 429 与窗口截止。

---

## 五、Given-When-Then

- When 只配 `{"preset":"groq","api_key":"..."}`，Then 启动即建内存账号、`/v1/models` 出现该层模型、
  请求出站带 Bearer，无需手写 `auths/`。
- When 同一模型在 Groq 与 Cerebras 都可路由，Then 选中"重置更近且未打满 RPM"的那层，
  `pickReason` 为 `free`，面板可解释为什么选它。
- When 某层返回 429 且 `Retry-After: 3600`，Then 该层 1 小时内不被选中，请求改走同模型其他层；
  无其他层时 429 原文透传，不伪装成 `no_healthy_account`。
- When 某层从未返回用量，Then 面板显示 `unknown`，且该层**不因未知被排除**。
- When `providers` 为空或旧配置不变，Then 行为与今日逐位一致（零回归）。
- When L3 开启，Then README 不出现"免费/不限量"承诺，错误文案标注第三方车道可失效。

---

## 六、非目标

- 不做 77 家全家桶、不做多租户计费/兑换码/OIDC。
- 不在本 PRD 实现 L3（指纹车道另立 REQ，默认关）。
- 不动 R8（CodeBuddy 报文内容）、R6（出站集中 `internal/upstream`）。
- 不把 `inference` 当 `observation` 汇报。

---

## 七、风险与未知

| 类别 | 内容 |
|---|---|
| 合规 | 多数免费层条款禁止转售/代理；仅限本人账号，README 必须保留免责段 |
| 漂移 | 免费额度政策按月变化；preset 不带核对日期就是"看起来能用其实 403" |
| 误判 | 把 429 当"该层不可用"会永久排除健康层——违反 AGENTS 四态纪律，必须有窗口而非永久 |
| unknown① | Kilo 是否真的免密（requires：本机一次 `/v1/models` 探针，不消耗生成） |
| unknown② | provider 429 当前是否已落 `NoteError`（requires：读 `handleErrorPath` 全路径或一次假上游实测） |
| unknown③ | Groq / Cloudflare / OpenRouter 2026-11 的免费额度与速率（requires：逐家官方文档核对，写进 preset notes） |

---

## 八、回滚

- 配置回滚：删 `free` 字段 / `preset` / 置 `enabled=false`，行为回到 `metered`。
- 代码回滚：还原 `QuotaKind`、`Presets` 新增项、`pickNonCredits` 的 `freeScore` 分支、
  429 窗口分支与对应测试；`providers` 为空路径零回归由现有测试守。

---

## 九、分期

| 期 | 内容 | 量级 |
|---|---|---|
| P0 | `quota=free` + `free` 元数据 + 2 家 preset（先 Groq、Cloudflare）+ 面板只读展示 + 零回归测试 | S（1–2 天） |
| P1 | `freeScore` 选路 + `lastUsed` 轮转 + 429 窗口 + 同模型降级 + pickReason | M（3–5 天） |
| P2 | L2 免密公共池探针与接入（`keyless` kind） | M |
| P3 | L3 指纹车道外置（单独立 REQ，默认关） | XL（持续维护） |
