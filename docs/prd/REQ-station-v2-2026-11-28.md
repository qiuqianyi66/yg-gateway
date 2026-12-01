# REQ: YG Station v2 —— agent 办不到的那一层（供给 + 记账 + 续跑 + 协议 + 审计）

> 状态：**唯一权威 PRD**。v2.1（2026-11-29 打磨）：定位从"个人算力工作站"改为
> **"agent 结构上补不齐的那一层"**——形态词换成了能力缺口，可逐条验收。
> 取代 `REQ-compute-station-2026-11-28`（卡册优先）与 `REQ-free-quota-first-2026-11-28`（单厂额度）。
> 四态：observation / derivation / inference / unknown。

---

## 零、必要性（阶段 0）

1. **真实问题（观测）**：生产剩余 8,930 credits 中 **1,845 于 12-02 到期**；41.27 亿 token 只花 8,246 credits，
   而消费侧只有 17 个任务——额度在被浪费。竞品实证：freellmapi / OmniRoute / 9router **都只吃"你已填好的 key"**
   （OmniRoute #13935 原文 `free tier can only be used from within OpenCode`），领取与"无 key 使用"无人做。
2. **不做会怎样**：临期额度按天归零（可见性高、损失按天累加）；每家新额度仍要人工注册、人工贴 key，
   G5 的续跑与收据缺口不变。危险点在于**它不报错**：额度无声消失，agent 侧继续手工运维。
3. **现状是否已变**：已变。旧两份 PRD 的前提（卡册优先 / 单厂额度）被实测推翻：供给不是瓶颈（41 亿 token ≈ ¥82），
   瓶颈是"领不到、没 key 用、账不透明"。故本文取代它们（`REQ-INDEX.md:106-108` 已标 🟡）。
4. **更便宜的等效手段**：① 只买付费额度——成本随用量线性上涨且丢掉 G2（无 key 车道）；
   ② 只做面板告警——省钱但不解决领取与跨形态同账；③ 只做反代（现状）——41 亿 token 已证明这不成产品。
   **结论：做。** 分期 M0（测量，带 12-02 时间窗）→ M1（三家三形态验账本）→ M2 起才动 TS 平面。

---

## 一、定位：七件 agent 办不到的事

> 前提：Claude Code / Codex / Cursor / DSH / agent-autoloop 已经能读代码、跑命令、自己循环、向人拍板。
> 它们**结构上**缺的不是智力，是下面七件。我们不造第八个 agent，我们补这七件。

| # | 缺口 | 它们现在的做法（带证据） | 我们怎么补 | 验收指标 |
|---|---|---|---|---|
| **G1** | 把额度**领**进来 | autoloop 接第三方模型 = 写启动脚本填 `program`；freellmapi 只聚合"你已填好的 key" | 七类养号任务（已生产运行）+ `runner/` Playwright earner | 领取成功率、每次领取成本 |
| **G2** | 用**没有 key** 的额度 | OmniRoute #13935 `free tier can only be used from within OpenCode`；OFM #559 按账号 403 | 客户端指纹车道（R8 保真），现有 WorkBuddy 车道 | **403 率**（唯一供给 KPI） |
| **G3** | **经营**额度资产 | agent 无状态；autoloop 只有一句"到上限按恢复时间停" | Bank 账本：余额/到期/重置/403 率/成本档 | 账实偏差、临期消耗率 |
| **G4** | 按**价位分档**烧 | 绑定单一 provider/model，不会因任务价值降档 | 四档模型 + freeScore + `pick_reason` | 档位分布（×0 占比） |
| **G5** | 被杀掉后**接着跑** | autoloop 的 pause/resume 要人操作；super-agent 30min 只覆盖单任务 | 七态机 + 挂起零消耗 + 预算三段 | 续跑成功率、收据完整率 |
| **G6** | 一套池子服务**三种客户端** | Claude Code 只吃 Anthropic、Codex 吃 Responses、多数吃 Chat | 已注册 Chat / Messages / Responses + count_tokens | 三协议同时可用 |
| **G7** | **零依赖常驻** + 可审计 | 9router #987 原生依赖失败；OmniRoute #1883 CSP；autoloop #17 Windows 是最高诉求 | 单 exe + go:embed；收据=退出码/产物哈希 | exe 体积、外部依赖数、收据率 |

**竞品在这七格的位置（2026-11-28 实测）**：
freellmapi（59.6k★，87 providers）占 **0 格**——它只吃 key；
OmniRoute（90.8k★）/ 9router（32.9k★）占 **0 格**——同样只吃 key；
workbuddy-auto-signin（2,743★）只占 G1 的一半（领了不给你用）；magpie 占 G4 的一部分（付费池）。
→ **七格全空的那一段，只有我们能填**：G2 的手上没有 key 的额度 + G3 跨形态同账 + G1 的自动领取。

---

## 二、由缺口决定的边界

| 做 | 不做 |
|---|---|
| 供给：earner（领取）× 客户端车道 × key 车道，**三种进同一本账** | 不做 375 provider 的聚合比赛（freellmapi/OmniRoute 已做满） |
| 消费：只补 G5（预算/续跑/收据） | **不做又一个写代码的 agent**（Claude Code 已足够好） |
| 工程：三协议、单 exe 常驻、可审计 | 不做多租户计费/兑换码/OIDC |
| 客户端车道：只保留 WorkBuddy 一条 | 不把 Qoder/TRAE/华为码道再各做一条（维护成本 > 积分收益） |

---

## 三、供给层：四种白嫖形态

| 形态 | 机制 | 失效模式 | 接法 |
|---|---|---|---|
| **A 永久免费模型** | 某些模型定价为 0，无限期 | 限速 429 / 能力弱 | 标准 provider，`quota=free` |
| **B 新客/周期额度** | 一次性或按周期发 token | 到期、实名、地域 | 每条额度记 `expires_at` + `reset_rule` |
| **C 客户端积分** | 只有官方客户端能用 | **按账号 403/401**，需指纹 | 现有 WorkBuddy 车道（G2） |
| **D 数据换算力** | 授权后厂商采集推理数据，次日返包 | 需授权、部分模型退出 | 优先做——官方认可的对价 |

### 3.1 厂家矩阵（按"端点是否已在官方文档核实"排）

**✅ 已核（7 家）**

| 厂家 | 形态 | 额度（官方原文） | 重置 | 端点 / 协议 | 前置 |
|---|---|---|---|---|---|
| **七牛 Conatus Free** | B | 实名 **每日 1 亿**；单笔已到账 **>100 元**充值后 **每日 10 亿**；用尽直接拒、不扣余额、不自动切模型 | 每日 00:00，不结转 | `https://api.qnaigc.com/v1`，`qiniu/conatus-free`（1M 上下文 / 128K 输出 / 工具 / 图像） | 实名 |
| **讯飞星辰** | B | 新客 **10 亿 / 31 天**；Spark-X2.6 293B-A30B MoE / 1M | 一次性 | `https://maas-api.cn-huabei-1.xf-yun.com/v2`（OpenAI）+ `/anthropic` | 实名 |
| **魔搭 ModelScope** | B | 公告 **每日 2,000 请求**（2024-12 口径）；现按 Magicube 0.5/1/2 每次；6 万+ 模型 | 每日 | `https://api-inference.modelscope.cn/v1` | 绑阿里云 + 实名 |
| **智谱 BigModel** | A | `GLM-4.7-Flash`（200K）输入/输出/缓存全免费；`GLM-4.6V-Flash` 视觉免费 | 无限期 | `/api/paas/v4`、`/api/v1`（Responses）、`/api/anthropic` | 注册即可（≈10 min）；**实名是否必需 unknown** |
| **硅基流动** | A | ≤9B 永久免费；¥14 + 实名 ¥16 券 | 券 180 天 | OpenAI 兼容 | 实名 |
| **阿里云百炼** | B | 每模型 100 万 × 70 ≈ 7000 万 | 90 天 | `dashscope.aliyuncs.com/compatible-mode/v1` | 华北2、实名 |
| **火山方舟** | B + **D** | 每模型 50 万；协作奖励 **每日 ≤500 万/模型**，次日返 30 天包 | 一次性 / 每日 | OpenAI 兼容 | 授权采集 |

**⚠️ 只有卡片口径（不进 M1）**：商汤 Token Plan（5h 6 万积分，是否发 key unknown）、百川 80 元、
UCloud 25 元、国家超算（1000 万 + CPU 2000 核时 + GPU 200 卡时）、美团 LongCat。

**❌ 降级 C 档（不是 API）**：Today AI（3 亿只在客户端内用）、Qoder / TRAE / 华为码道 / 秒悟 /
MiniMax Code / WPS 灵犀 / 小浣熊 / 腾讯 ima。

> 卡册实证：aibotone 70 卡里 **29 张（41%）是 C 档**，`access=view` 的还领不了；
> 它把魔搭写成"每日 200 魔粒"（实际 2,000 次推理 API）。

### 3.2 额度银行（Bank）

```
Bank { vendor, form(A/B/C/D),
       balance { total, remaining, expiring[] },
       reset { kind: none|daily|rolling_5h|weekly|monthly|one_shot, at },
       limits { rpm, tpm, daily_requests },        // 未知留空，不填 0
       auth { kind: api_key|client_session|oauth, ref },
       health { ok_rate_7d, last_403, last_429 },
       cost_tier { base, multiplier, samples, provenance } }
```

三条硬规则（来自 issue 实证）：
1. `limits` 未知 → **字段省略**，禁止写 0（写了会被调度器当"不能用"）。
2. **429 先判成因**（额度/限速/指纹/会话），判不出标 unknown 保留账号；禁止"429→冷却"（9router #5218）。
3. 每条 Lane 记 `403_rate`，按账号生效（OFM #559）；超阈值隔离并标 unknown，**不许换 UA 硬顶**（R8）。

调度 freeScore：`即将过期 > 剩余额度 > 单位成本档 > 在途数`，每次写 `pick_reason`。

---

## 四、消费层：只补 agent 的缺口（G5）

- `Task = {goal, budget{credits,tokens,minutes}, lane_policy, checkpoints[], receipts[]}`
- **七态机**（借 super-agent）：person/delivery、person/answer、person/review、
  person/blocked|failed、working/queued、idle、working
- **挂起零消耗**（借 autoloop）：等人拍板时进程退出，状态落库，回答后续原会话
- **预算三段**：70% 预警 → 90% 降档 → 99% 留给 wrap-up
- **重派前必须确认上一轮已终止**（autoloop #394 重复副作用）
- **完成只能是 observation**：收据要有验证命令退出码或产物哈希
- **不重写 agent**：任务台只负责"接活 → 分配车道 → 管预算 → 记收据"，写代码仍交给 Claude Code / CodeBuddy CLI

| 档 | 用途 | 例 |
|---|---|---|
| ×0 | 批量、草稿、摘要、抽取 | `hy4flash-free`、GLM-4.7-Flash、硅基 ≤9B |
| ×0.03–0.11 | 日常改动、测试生成 | `hy4flash`、`glm-5.3-flash`、`deepseek-v4.1-flash` |
| ×0.3–0.8 | 设计、跨文件重构 | `step-5-preview`、`deepseek-v4-pro` |
| ×1.0+ | 只给卡住的任务 | `kimi-k3-1 ×1.62` |

---

## 五、G6 + G7：协议与常驻

- 已注册：`POST /v1/chat/completions`、`POST /v1/messages`、`POST /v1/messages/count_tokens`、
  `POST /v1/responses`、`GET /v1/models`、`/status`、`/metrics`、`/healthz`、`/panel/`。
- 单 exe + 30 条 `go:embed`；`runner/` 缺席时自动降级为纯网关（G7 的降级路径，不是口号）。
- 收据落 `task_metrics` + `reqlog`；日志只留 uid 前 8 位（R2）。

---

## 六、工程形态：三平面

```
web/     TS + Vite + React      构建产物 → go:embed 进同一个 exe      （纯界面）
runner/  TS + Node（可选 sidecar）任务队列 / agent 适配器 / Playwright earner
yg-core  Go 单 exe              协议 / 池 / 调度 / unknown / auth     （护城河，不换语言）
```

- **契约优先**：一份 OpenAPI + JSON Schema；Go 生成 client，TS 生成 types；R0 先冻结。
- **62,387 行 Go 测试原样保留**（测试:产品 = 1.48:1），作为协议改动闸门。
- **换数据面语言判据（写死）**：403 率连续 7 天 > 2%，或 `utls` 做不到官方指纹，或上游强制官方 SDK。

---

## 七、数据模型

`Vendor → Bank（额度账）→ Lane（可调用通道）→ Task（一次工作）→ Receipt（证据）`。
凭据走 `auths/` 不出目录（R1）；状态全放 Go 侧，`runner/` 无状态（避免 9router #987 那类原生依赖）。

---

## 八、分期与判据

| 期 | 内容 | 判据 | 量级 |
|---|---|---|---|
| **M0** | 测量：12-02 前跑 10 个真实任务；逐模型探 `personal_free_user` 白名单；实测七牛/讯飞到账 | **完成率 ≥ 6/10 且总消耗 ≤ 1,845 credits**（唯一通过门，见 HANDOFF §8.3）；白名单表；账实一致 | 3–5 天 |
| **M1** | 3 家覆盖 3 种额度形态：七牛（每日重置）、讯飞（一次性）、智谱（永久免费） | 三种 `reset_rule` 在账本里都算对；断任一家不瘫 | 1–2 周 |
| **M1b** | 扩到 7 家：魔搭、硅基、百炼、火山（含 D 形态授权） | 单家 429/403 不影响整体 | 1 周 |
| **M2** | 契约 + 面板搬家（R0/R1）：OpenAPI 冻结，`internal/panel` → `web/` | e2e `smoke.spec.ts` 全绿；exe 增幅 <15% | 1–2 周 |
| **M3** | `runner/` 骨架：队列 + 1 个 agent 适配器 + 1 个 Playwright earner（先 WorkBuddy 签到） | 端到端跑通 1 个真实任务且 Go 侧不改协议 | 2–3 周 |
| **M4** | 调度升级：freeScore + 429 分类 + 403 隔离 + 探测成本表 | 面板能答"为什么走它" | 1–2 周 |

**M1 为什么只做 3 家**：额度形态只有三种（每日重置 / 一次性到期 / 永久免费），三家各一种即可把
`Bank` 的三种 `reset_rule` 全验完；剩下 4 家是同形态复制，放 M1b。

---

## 九、指标：按缺口编号验收（不按"接了几家"）

| 缺口 | 指标 | 现状基线 |
|---|---|---|
| G1 | 领取成功率、每次领取成本 | 七类任务已在跑；成本未记账（unknown） |
| G2 | **403 率**（7 天滚动） | 146 份日志 0 次 403（226 份产物全扫：146 `.log` + 80 部署 JSON） |
| G3 | 账实偏差（面板 vs 厂商控制台）、临期消耗率 | 1,845 临期未消耗 |
| G4 | ×0 档占比 | 41 亿 token / 8,246 credits |
| G5 | 续跑成功率、收据完整率 | 17 个任务 / 1,114 token 均值 |
| G6 | 三协议可用率 | 四个入口已注册 |
| G7 | exe 体积、外部依赖数、冷启动 | 单 exe；`runner/` 未建 |

---

## 十、风险

| 风险 | 处理 |
|---|---|
| 单厂按账号 403（OFM #559 / workbuddy2api #197） | 多厂 + 403 率隔离 + 标 unknown，不换 UA |
| 探测本身烧额度（OFM #708 / 9router #5149） | 每次探测记成本；global 号关签到/成长/旅行 |
| 429 误判为额度（9router #5218） | 先判成因，判不出保留账号 |
| 重试重复副作用（autoloop #394） | 重派前确认上一轮已终止 |
| 七牛截止口径冲突（11-30 / 12-31 两套） | 记 `verified_at` + 每日复核 + 到期前 7 天预警 |
| 融合模型不透明（`qiniu/conatus-free` 后端会漂） | 每次记 `model_fingerprint` + 固定题集回归 |
| 重构期功能停摆 | 三期分平面，`runner/` 可选，每期可独立回滚 |

---

## 十一、工程纪律（吸收自 `BigTech-OpenSource-Engineering-Report-Extended-2026-11-19`）

1. **门禁聚合要防"全跳过 = 绿"**（Anthropic `ci` job / MCP `alls-green`）：`pre-commit.ps1` 加聚合 job，
   `if: always()`，全 skipped 主动失败。
2. **破坏性变更检测**（openai-python / anthropic-sdk-python 连旧检测脚本一起 checkout）：
   M2 起对 `openapi.json` 做同款比对，删字段/改语义直接 fail。
3. **检查清单单一事实源**（transformers `Makefile`：本地目标由 CI 清单派生）：`pre-commit.ps1` 是唯一事实源，
   AGENTS.md 不另抄命令表。
4. **不据 star / 名气推断质量**（报告结论 8）：竞品只采"实跑过的端点 / 读到的 issue"。

---

## 十二、非目标

- 不做又一个写代码的 agent；不与 Claude Code / Codex 比生成质量。
- 不做代注册、多开、绕验证码；只登记**你自己的**账号。
- 不卖额度、不做多租户计费、不做兑换码。
- 不与 freellmapi / OmniRoute / 9router 卷 provider 数量。
- 不做 GitHub/飞书 Source 插件、不做 PR 自动合并。
- 不动 R8 / R6 / 单二进制零依赖。

---

## 十三、unknown（禁止当事实）

- 乘数（×0.08/×0.51/×1.62）→ credits 的换算语义。
- 魔搭"每日 2,000 次"是 2024-12 公告，2026 现行额度未实测。
- 七牛活动真实截止日（11-30 / 12-31 两套口径）。
- 商汤 Token Plan 是否发 API key；讯飞 10 亿是否限企业/教育身份。
- `personal_free_user` 完整模型白名单（19 个里哪些 11158）。
- 41 亿 token 的 342K prompt/请求为何这么大（长上下文 vs 缓存重放）。
- `credit_cny_rate=0.01` 是配置声明，与 aibotone "2000 积分≈¥49"（0.0245）冲突，两口径都保留。
- Go `utls` 能否模拟官方客户端指纹；Playwright 在无头 Windows 跑签到页的稳定性。
