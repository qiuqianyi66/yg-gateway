# REQ: 个人算力工作站（YG Station）——产品重定位（2026-11-28）

> 状态：**已被 `REQ-station-v2-2026-11-28` 取代（定位、供给层、分期均以 v2 为准）**；本文保留为 M1–M6 模块细节与风险表附录。
> 一句话：**不是 CodeBuddy 反代，是"领算力 → 管额度 → 一条入口 → 跑完任务"的个人工作站。**
> 参考对象：aibotone.com（模式）、magpie（调度）、dsh-our-free-model（免费供给）、
> context-mode / planning-with-files（上下文与续跑）。

---

## 零、必要性（阶段 0，2026-11-29 补记）

1. **真实问题（观测）**：生产 4 个号、剩余 8,930 credits，其中 **1,845 于 12-02 到期**；实际只服务 17 个任务。
   额度"领得到、管不住、用不掉"三类症状都在日志与 `/status` 里可见。
2. **不做会怎样**：临期额度按天归零且不报错；领取动作继续散在人工与各家控制台之间，无法核算成本。
3. **现状是否已变**：已变。提出本文时假设"供给是瓶颈"，实测 41.27 亿 token 仅耗 8,246 credits，
   瓶颈转到"领不到 / 没 key 用 / 账不透明"，因此定位层已被 `REQ-station-v2` 取代。
4. **更便宜的等效手段**：只做卡册信息站（aibotone 已做，且 41% 是 C 档不可用）；只买付费额度（丢 G2 能力）。
   **结论：降级做** —— 本文只保留 M1–M6 模块细节与风险表，产品定义以 `REQ-station-v2-2026-11-28.md` 为准。

---

## 一、aibotone 到底是什么（决定我们学哪一半）

官方 `llms.txt` 自述："面向 AI 新手的一站式基地：整理免费算力领取入口、AI 工具安装包和项目教程。
**不是模型厂商官网，也不直接发放大部分免费额度。**"

它真正在卖的是**信息差 + 领取动作的记账**：

| 模块 | 实测内容 |
|---|---|
| 白嫖算力 | **47 张卡**（AWS $100、阿里云 2000 积分、WorkBuddy 20 元代金券、硅基流动 350 积分、1.3 亿 token…），今日 45 个待领，标价约 ¥1,263 |
| 卡册机制 | 蓝/金/彩虹卡按价值 ¥10/50/100 分档，每天领 7/15/30 天、每月领 2/3/6 个月；13 枚勋章；每日打卡满 3 个得 5 金币 |
| 下载区 | 8 款 Agent 安装包（Codex、Claude、GrokBot、**Workbuddy**、DeepSeek Harness、Zcode、Obsidian、CC Switch）+ 1800 个 Skill 合集 |
| Skill 榜 | 按 8 类用途、每类按 Star 取前 50（2026-11-09 批次约 372 个） |
| 教程 | "领算力（5 分钟）→ 装工具（10 分钟）→ 做作品（1 小时）" |
| 特价 API | **已暂停开放**（`/api` 页原文） |

结论：**它把"领"做成了内容站，把"用"留给了别人。** 卡领到了，没有一个东西把它变成可调用的算力——
这正是工作站能吃掉的一半。

---

## 二、定位：从"领额度"改为"把算力用掉"（实测数据推翻了前三轮）

> **2026-11-28 三轮修正**（决定性证据见 `docs/research/direction-decision-2026-11-28.md`）：
> 本机生产实例实测——**41.27 亿 token 只花了 8,246 credits（约 ¥82）**，
> 而剩余积分里 **1,845 credits 会在 4 天内过期**；养号七类任务（checkin/travel/activity/keepalive/
> blackcat/growth/snapshot）已经在跑，两个 cn 号 `checkin_done=true`。
> **供给不是瓶颈，消费才是**：12,057 个请求背后只有 **17 个被度量过的任务**。
>
> 同时间窗的市场证据：agent-autoloop **25 天 6,715★ / 1,247 fork**，卖点正是
> "后台自己接活、自己跟进到底、平时不烦你、拿不准才发卡片"——**需求在消费侧**。

市面上的位置，各占一段（仍然有效）：

| 玩家 | 占住的动作 | 不做的 |
|---|---|---|
| aibotone | **领**（入口 + 打卡 + 卡册，信息站） | 不接、不用、不跑 |
| workbuddy-auto-signin（2.7k★） | **领**（自动执行：签到/连登/补签/任务/盲盒） | 只用 2 家、不管"领完怎么用" |
| agent-autoloop（**6.7k★ / 25 天**） | **跑**（后台接活、卡片拍板、挂起零消耗、事件溯源、8 层跳数熔断） | 不碰供给；额度感知只有"订阅上限到点停派活"；第三方模型靠外部 `program` 脚本 |
| OmniRoute（90.9k★）/ 9router（32.9k★） | **接 + 调度**（国际免费 provider 池） | 不领、无中国平台、不跑任务 |
| magpie（42.7k★） | **管 + 调度**（付费套餐池、5 种路由） | 不领、不跑任务 |
| dsh-superagent-prototype（24.8k★，1 commit） | **跑**（七态机、注意力纪律、持久 effects） | 不做额度供给；429 只对同一 provider 退避 3 次 |

**我们的位置（唯一）：供给已经在手 + 执行层全部外包给我们自己**：

> 它是**既懂"这笔 token 值多少钱"、又能决定"这一轮该烧哪条道"的那一层**。
> 别人（autoloop / super-agent / DSH / Claude Code）只要把 `program` 指向我们，
> 就拿到"按价位分档烧 + 撞墙自动换道 + 余额/临期可解释"的后端。

### 不是什么（防止又做回管道）

- 不是又一个 OpenAI 反代（`/v1` 只是出口之一）。
- **不是"再多接 10 个平台"**——实测已经领到用不完（1,845 credits 即将过期）。
- 不是内容站/资料包电商（不卖课、不卖卡、不做联盟）。
- 不是多租户 SaaS（单机、单用户、零遥测）。
- 不是"刷号农场"（只登记**你自己的**账号，代领不等于代注册）。
- **不重造任务队列内核**（autoloop/super-agent 已做完，借语义不抄代码）。

---

## 三、用户旅程（3 分钟 / 30 分钟 / 长期）

1. **3 分钟看到价值**：下载单文件 → 打开面板 → 卡册里已有 10 张"示例卡"（灰的，标 unknown）→
   点"登记我的第一个账号" → 该卡变亮 → `/v1/models` 里出现一条通道 → 发一次请求成功。
2. **30 分钟把白嫖跑起来**：登记 5–10 个平台 → 开启每日领取 → 面板显示"今天领到 ¥X，待领 N 个"→
   到期/重置提醒进日历。
3. **长期**：任务台里跑真实任务，看到"这个任务花了多少、用的哪张卡、断在哪、续上没有、证据是什么"。

---

## 四、模块与 P0 契约

### M1 卡册（Card Ledger）——学 aibotone 的"集卡"，但每张卡能点开就用

```go
type Card struct {
    ID          string   // 稳定 id
    Platform    string   // workbuddy / qoder / kimi / cerebras / aws ...
    Kind        string   // subscription | free_tier | trial | coupon
    FaceValue   Money    // 面值，可为 unknown
    Status      string   // unclaimed | claimed | active | exhausted | expired | unknown
    ValidUntil  *time.Time
    ResetRule   string   // daily | weekly | rolling_5h | monthly | none
    AccountID   string   // 关联账号（可空）
    LaneID      string   // 关联通道（可空）
    Provenance  string   // observation | derivation | inference | unknown
}
```

- 状态只用四态：`unknown` 不能显示成 0 或"没有"。
- 卡面值必须带核对日期（`notes: "2026-11-26 官方页"`）。
- **卡是可执行对象**：`status=claimed` 且 `LaneID` 非空时，卡册页可直接"试一发"。

### M2 领取（Earn）——把养号从"CodeBuddy 专用"变成"平台插件"

- 每个平台一个 `earner`：`checkin / streak / daily_task / coupon / invite`。
- **功能验收基线 = workbuddy-auto-signin（MIT，2.7k★）**：签到、连登兑换、断登补签、
  领任务、盲盒、定时任务零 Token 静默。机制参考其源码，实现自己写（Python→Go，进单二进制）。
- 首批 earner 顺序：WorkBuddy（已有养号）→ Qoder CN / TRAE / 华为码道（签到类）→
  商汤 / 七牛 / 魔搭（自动到账类，只需查询确认，不需点击）。
- 调度：按 `ResetRule` 生成下次执行时间；失败退避；**同一天同一平台只跑一次**（幂等键 = 平台+日期+任务）。
- 结果只记观察：`{at, task, result, evidence_url/截图哈希}`；领没领到不确定就记 `unknown`，不装成功。
- **不做代注册、不做多开、不绕验证码**；只操作用户已登录的会话。

### M3 接入（Lane）——卡 → 通道

- `Lane = {provider, base_url, models[], auth_ref, quota{free/metered}, limits{rpm,tpm}, card_id}`。
- 复用现有 `providers[]`，补 `quota=free` 与 `free{reset,rpm,tpm}`（见 `REQ-free-quota-first` §四）。
- 无 Key 形态（keyless）只对白名单 preset 开放，默认关。

### M4 调度（Route）——学 magpie 的 `smart`，但加"卡"的维度

- 排序键：`重置更近` > `卡面值剩余估计` > `在途更少`；单层内按 `lastUsed` 轮转。
- 429 → 记窗口（`Retry-After`，缺省按 `reset`），窗口内跳过，降级同模型其他卡。
- **相对 super-agent 的增量价值**：原型对 429 只对同一 provider 退避 3 次，额度真耗尽就 blocked 等人；
  我们**跨免费车道降级**——这是供给层独有的、执行层做不到的事。
- `pickReason` 落盘：为什么选这张卡，面板可解释。

### M5 任务台（Work）——对齐 DeepSeek super-agent 原型的执行纪律

> 参考 `docs/research/super-agent-study-2026-11.md`：官方原型 deepseek-ai/dsh-superagent-prototype
> 已把"执行层"做完，我们**借它的语义、不重造轮子**，精力压在它不做的额度供给上。

- `Task = {goal, budget{tokens,money,time}, lane_policy, checkpoints[], receipts[]}`。
- **七态机**（first-match-wins，面板只列 person 态）：person/delivery、person/answer、person/review、
  person/blocked|failed、working/queued、idle、working。
- **注意力纪律**：只在被请求或规则允许时行动；只在人必须行动或能用结果时说话；一次问一个结构化问题；
  按影响停而非按努力停；draft 标 unfinished、failure 报 failure、绝不为不问人而绕过 limit。
- **持久恢复**：先存后做 + effects 队列（launch 5s→300s×3、delivery/relay 2s→60s、reply 5s→300s）；
  重启带 recovery note（先查目录/git/远端再重复对外动作），最旧优先；瞬时 408/429/5xx 退避 3 次，
  失败 turn 在 15/30/60s 收继续消息。
- 预算到 70% 预警、90% 降级、99% 留给官方 wrap-up。
- 断点：原生 resume 优先（保 prompt cache），失败降级 ≤2KB prompt packet。
- 收据：模型、卡、token/缓存、工具调用、文件 diff、验证命令与结果；"完成"只能是 observation。

### M6 出口（Serve）

- `/v1/chat/completions`（现有）+ `/v1/models`（标出每条通道属于哪张卡）+ 面板 + `yg` CLI。
- 面板首页三块：**今天能领多少 / 现在能用几条 / 这个月花了多少**。
- **一等验收项：可被 super-agent / DSH / Claude Code / Codex 当模型后端**——OpenAI 兼容、稳定 model id、
  网关 token。旁证：社区 super-agent 实现默认测试配置即指向 Magpie+WorkBuddy 池
  （`http://127.0.0.1:3425/v1` / key `magpie` / `workbuddy/deepseek-v4.1-flash`），yg-gateway 正是这个槽位。

---

## 五、数据模型（最小集）

`Account`（平台+凭据引用）→ `Card`（额度资产）→ `Lane`（可调用通道）→ `Task`（一次工作）→ `Receipt`（证据）。
五张表，全部本地 SQLite 或 JSON 文件；凭据仍走 `auths/`，不出目录（R1）。

---

## 六、非目标

- 不做资料包/课程/联盟返利（aibotone 的电商那半）。
- 不做 77 家全家桶式 provider 堆砌；先做 10 张真实卡。
- 不做 keyless 指纹车道默认开启。
- 不做多租户、计费、兑换码。
- 不做 GitHub/飞书 Source 插件、不做 PR 自动合并守卫（执行层的事，super-agent 原型已做完）。
- 不与 OmniRoute/9router 正面卷国际免费 provider 聚合；需要时把它们的出口当一条普通 Lane 接进来。
- 不动 R8 / R6 / 单二进制零依赖。

---

## 七、分期（三轮修正后：消费侧优先）

| 期 | 内容 | 交付物 | 量级 |
|---|---|---|---|
| **M0** | **测量先行（不写功能）**：用即将过期的 1,845 credits 跑 10 个真实任务，量出①每任务烧多少 credits/多少分钟 ②×0、×0.03、×0.11、×0.51 四档模型的质量差（用验证命令通过率，不看自述）③一个号一天签到+成长任务补多少 | 三个数 + 一份对照表 | S（3–5 天） |
| **M1** | 任务台：规则→派活→挂起零消耗→卡片拍板→续跑→收据（借 autoloop 语义）；模型分档选择（批量走 ×0/×0.03，难任务留 ×0.5+） | 任务能被跑完、能解释花了多少 | L（3–4 周） |
| **M2** | 跨道降级（429 换号/换层）+ 修 token 估算器（20 条 calibration 样本已够）+ 临期 credits 主动消费 | 撞墙不等人、预算不说谎 | M（1–2 周） |
| **M3** | 旧账处置：2 个停摆 25 天的 global 号（trial 复活 or 删除）；earner 仅按需扩（Qoder CN/TRAE 等 **只在实测确有缺口时**才做） | 供给不留死账 | S |
| **M4** | 薄 DSH/autoloop 插件（`program` 脚本即接）把工作站注册成模型后端 | 借宿主分发 | S |

> 三轮修正说明：一轮"手工卡册先行"→ 二轮"领取自动化先行"→ **三轮"测量 + 消费侧先行"**。
> 依据是实测：41 亿 token 只花 ¥82，1,845 credits 四天内过期，养号七类任务已在跑。
> **继续加"领"的动作会产生更多过期积分，不是价值。**
> M1 判据事先写死：若 10 任务总消耗 < 1,845 credits 且完成率 ≥ 6/10 → 消费侧优先成立；否则退回供给侧（先复活 global 号）。

---

## 八、指标（自己用自己的数据，全部可实测）

- 资产：剩余 credits / **临期 credits 及其到期日**（当前实测 1,845 / 12-02、12-05）、活跃 Lane 数。
- 供给健康：健康账号占比（当前 2/4）、停摆天数（global 2 号已 25 天）。
- 消费：每任务 credits 消耗、每任务 wall-clock、模型档位分布（×0 / ×0.03 / ×0.11 / ×0.51）。
- 交付：任务完成率（以验证命令为准）、中断率、续跑成功率、收据完整率。
- 说真话：token 估算 `est_vs_upstream` 的 median 应从 0.08 修到 ~1.0。

---

## 九、风险

| 风险 | 处理 |
|---|---|
| 平台条款/封号 | 只登记本人账号；不做代注册/多开/绕验证；README 明确免责 |
| 凭证安全 | 沿用 R1（不出 `auths/`）、R2（日志脱敏）、Windows ACL |
| "领"变"刷" | 每个平台每天幂等一次；速率上限写进 earner 配置 |
| 免费政策漂移 | 卡面值与规则必须带核对日期；过期即标 `unknown`，不静默归零 |
| 范围膨胀 | 每期只加一个模块；M3 之前不做内容层 |
| **按账号 403 `request illegal`**（OFM #559 / workbuddy2api #197/#215） | 每条 Lane 记录 403 率；403 按账号生效，单号超阈值即隔离并标 unknown；不许换 UA 硬顶（R8） |
| **探测本身烧额度/撞 429**（OFM #708 / 9router #5149 / 本机 `soft_rate`） | 每次探测记成本；global 号关闭签到/成长/旅行三类必然失败的任务；保活频率单独配额 |
| **429 误判为额度耗尽**（9router #5218 三层真因） | 429 先判成因（额度/限速/指纹/会话）；判不出标 unknown 并保留账号，禁止直接冷却 |
| **重试造成重复副作用**（agent-autoloop #394） | 重派前必须确认上一轮已终止；未确认则保留跟踪并转人工 |
| **模型白名单**（本机 `11158 personal_free_user`） | `/v1/models` 只列本类型实测可用的模型；未探测过的标 `unknown`，不列成可用 |
