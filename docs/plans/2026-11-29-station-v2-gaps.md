# PLAN — YG Station v2：补 agent 办不到的七件事（门 1 需求分析，2026-11-29）

> 方法：plan-control 五道门（门 1 需求分析 → **硬停等批准** → 门 2 编码 → 门 3 测试 → 门 4 评审 → 门 5 部署）。
> 依据：`docs/prd/REQ-station-v2-2026-11-28.md`（v2.1，七缺口定位）、
> `docs/research/context-2026-11-28.md`（§零 重述）、`docs/research/issues-evidence-2026-11-28.md`。
> 本文件只覆盖 **M0 + M1**（3–5 天测量 + 1–2 周三家接入），不覆盖 M2 起的 TS 平面。

---

## 0. 骨架

```
M0（测量，先做，有时间窗）
  F7 估算器校准 ─┐
  F6 global 收敛 ─┼→ 用真实任务量出「每任务 credits/分钟」「白名单表」
  F5 探测成本   ─┘
        │
        ▼
M1（供给，三家覆盖三种额度形态）
  F1 Bank/FreeSpec（数据结构）
        ├→ F2 七牛（reset=daily）
        ├→ F3 讯飞（reset=one_shot，31 天）
        └→ F4 智谱（reset=none，永久免费）
        │
        ▼
  F8 earner 可行性（Playwright 单点验证，不产品化）
```

---

## 1. 承重墙（需求触及必须显式声明，默认不改）

| 墙 | 位置 | 本计划是否触及 |
|---|---|---|
| 上游报文（R8） | `internal/upstream/headers.go` / `client.go` / `useragent*` | **不触及**（只改 provider 选择，不改报文） |
| 凭证不出目录（R1） | `internal/auth` / `auths/` | 触及：只加 `provider`/`api_key` 读取，不改 Lock/refresh 语义 |
| 选号权重 | `internal/pool/pick.go`（credits/floor/到期） | 触及：新增 `form` 维度，**credits 路径逐位不变** |
| 单 exe 构建 | `cmd/server` + 30 条 `go:embed` | 不触及（本计划不建 `web/`/`runner/`） |
| 出站集中（R6） | `internal/upstream` | 触及：新增两个 OpenAI 兼容 base_url，仍走同一出站层 |

**红线**：R1 凭证、R2 日志脱敏、R6 出站集中、R8 报文不改名、R15 替换前备份、四态（unknown 不写 0）。

---

## 2. 功能点（F 编号，每条 ≤4h）

### F1 · FreeSpec：把"额度形态"变成数据（M1 前置）

- 落点：`internal/provider/provider.go` 加 `FreeSpec{Vendor, Form(A/B/C/D), ResetKind, ResetAt, Limits{RPM,TPM,DailyRequests}, ExpiresAt, VerifiedAt}`；
  `internal/pool/entry.go` 只读投影到 `/status`。
- 不落库、不改 `credits` 语义。
- **GWT**
  1. Given `Form=B, ResetKind=daily`；When 序列化 `/status`；Then 出现 `reset.kind=daily`。
  2. Given `Limits.RPM` 未知；When 序列化；Then **字段缺失**（不是 0）。
  3. Given 旧 provider 无 FreeSpec；When 启动；Then 行为逐位不变，`/status` 不新增必填字段。
  4. **牙齿**：把未知 RPM 写成 0 → 测试 2 FAIL；给旧 provider 强塞 FreeSpec → 测试 3 FAIL。

### F2 · 七牛 Lane（reset=daily 的代表）

- 落点：`config.providers[]` + `internal/upstream` 既有 OpenAI 兼容通道；新 model alias `qiniu-conatus-free`。
- 关键：**403/429 分类**。额度用尽七牛是"拒绝请求"（文档原话），必须与"鉴权失败"分开。
- **GWT**
  1. Given 已填 key；When `POST /v1/chat/completions`（model=alias）；Then 200，usage 落桶。
  2. Given 上游 403 且 body 含额度语义；When 处理；Then Lane 标 `exhausted`（当日），**不永久禁用**。
  3. Given 上游 429；When 处理；Then 记窗口 + 保留 Lane，`pick_reason` 写明原因。
  4. **牙齿**：把额度 403 当鉴权失败永久禁用 → 测试 2 FAIL。

### F3 · 讯飞 Lane（reset=one_shot 的代表）

- 落点：同上，base_url `https://maas-api.cn-huabei-1.xf-yun.com/v2`，modelId `spark-x2.6`。
- 只接 **OpenAI Chat** 端点；`/anthropic` 出站留 M1b（现在没有出站 Anthropic adapter，标 unknown）。
- **GWT**
  1. Given 10 亿额度、`ExpiresAt` 已填；When 查询 `/status`；Then 展示剩余天数。
  2. Given `ExpiresAt` 已过；When 选号；Then 该 Lane 不参与（不计 429，不冷却）。
  3. **牙齿**：过期 Lane 仍参与选号 → 测试 2 FAIL。

### F4 · 智谱 Lane（reset=none 的代表）

- 落点：同上，`https://open.bigmodel.cn/api/paas/v4`，model `glm-4.7-flash`。
- **GWT**
  1. Given 无到期时间；When `/status`；Then `expires_at` 缺失，且不被判为"过期"。
  2. Given 三家同时可用；When 选号；Then 按 freeScore 排序，`pick_reason` 可读。
  3. **牙齿**：把"无到期"当"已过期" → 测试 1 FAIL。

### F5 · 探测成本记账（G1/G3 的度量基础）

- **已实施（2026-11-29，`.harness/changes/feat-probe-ledger/`）**：
  `internal/metrics/probe.go` 账本（kind × lane 的 attempts/failures/latency）+ `internal/scheduler/probe.go`
  的 `ProbeSink` 接口 + `probeDo` 包装器；接入 **checkin / activity / keepalive / blackcat** 四族
  （blackcat 是唯一真烧额度的族）；`/metrics` 暴露 `probe_attempts_total` 等三条。
  scheduler **不 import metrics**（装配层注入），依赖方向不变。
- **成本口径（四态，别改）**：`credits_delta` 一律 unknown——调度器读不到账单与探测前后余额差，
  账本无样本时 `probe_credits_total` **整块省略**，禁止写 0。
- **GWT（已过）**
  1. Given 一次 checkin；When 完成；Then 账本出现 1 行 `kind=checkin lane=cn`。
  2. Given 上游返回错误码；Then `attempts=2 / failures=1`（失败也记账）。
  3. **牙齿**：去掉失败路径记账 → 测试 2 FAIL。
  4. Given global 号；When tick；Then 零探测（门控在记账之前）。
- **F5b（未做，别当成做完了）**：travel（多跳状态机）/ growth（独立 hook）/ snapshot（无上游）三族未接；
  credits 真实消解需要一次「探测前后余额快照」或厂商账单。

### F6 · global 号任务收敛（旧账，立即止损）

- **前提已实测修正（2026-11-29）**：排程侧的 global 门控**早就存在**，F6 原假设（"排程仍在跑签到"）不成立。
  实测证据：`scheduler.go:580`（checkin）、`travel.go:65`、`streak.go:30`、`blackcat.go:43`、
  `panel/taskcenter.go:111/264/572` 均已按 `IsGlobal()` 跳过；`login.go:269`、`import.go:134` 也已分流到
  「注册激活 + trial」。
- **真实漏点只有一个**：`internal/panel/panel.go` 的 `accountCheckin`（面板单号签到按钮）只挡了企业号，
  没挡 global → 每次点击对 global 打一次 `POST /v2/billing/meter/daily-checkin`，恒 400 `10001`
  「签到活动未开启或已过期」。日志实证 **8 次空转**（uid 838f8334 / d5f22fff，credits 240 上下；
  另 5 次 `10001` 是 cn 号「今天已签到」的幂等拒绝，无害）。
- 落点（已实施，见 `.harness/changes/fix-panel-checkin-global/`）：`panel.go` 加 `a.IsGlobal()` 分支，
  只提示 + 刷余额，**不补调** activation/trial（那两条登录/导入已覆盖，`cmd/trial` 可批量，多点一次只放大风控面）。
- **GWT**
  1. Given global 号；When `POST /panel/api/accounts/{uid}/checkin`；Then **`daily-checkin` 零命中**、
     `checkin_message` 含 "global"、`checkin_done=false`、余额照常刷新。
  2. Given cn 号；When 同一端点；Then 签到与余额行为逐位不变（原 5 个用例全保留）。
  3. **牙齿**：去掉 `IsGlobal()` 分支 → 测试 1 FAIL（已实跑验证：`命中 1 次`）。
- **不做**：排程侧不再动（已合规）；activity 对 global **保持上报**（PR #45 实测国际版 `/v2/report` 可用、
  点亮连登；原计划"跳过 activity"是错的前提，撤销）。

### F7 · token 估算器校准（20 样本已够）

- 落点：`internal/prompt`（估算器）：用 `guardrail_stats.calibration_samples` 拟合倍率，median 目标 1.0。
- **GWT**
  1. Given 20 条样本；When Fit；Then 估/实 median ∈ [0.8, 1.2]。
  2. Given 无样本；Then 保持原行为并标 unknown（不猜）。
  3. **牙齿**：无样本时硬套倍率 → 测试 2 FAIL。

### F8 · earner 可行性（单点验证，不产品化）

- 落点：`docs/research/` 一份实跑报告 + 临时脚本（不进仓库主链路）。
- 判据：无头 Windows 上跑通 WorkBuddy 签到 1 次，产出截图 + 结果；**失败就写 unknown，不做第二家**。
- **GWT**
  1. Given 本机已登录的浏览器 profile；When 跑脚本；Then 得到签到成功/失败的**可核验证据**（截图 + DOM 文本）。
  2. Given 需要人工验证码；Then 脚本停下并报 `needs_human`，不硬闯。
  3. **牙齿**：把"兜底猜测成功"当结果 → 验收直接判 FAIL（人工复核截图）。

---

## 3. 排期（按 4h 块）

| 天 | 上午 | 下午 |
|---|---|---|
| D1 | F6（旧账止损） | F5（探测成本） |
| D2 | F7（估算器）+ M0 任务 1–3 | M0 任务 4–10（量 credits/分钟） |
| D3 | F1（FreeSpec） | F2（七牛） |
| D4 | F3（讯飞） | F4（智谱） |
| D5 | F8（earner 单点） | 门 3 测试 + 门 4 自评 + 报告 |

**M0 的时间窗**：1,845 credits 于 **2026-12-02** 到期；D2 必须落在 12-01 前。

---

## 4. 三条待确认（带推荐答案，一轮问完）

| # | 问题 | 推荐 | 理由 / 影响 |
|---|---|---|---|
| Q1 | M0 是否现在开跑（D2 起） | **是** | 12-02 后 1,845 credits 归零，这是唯一带时间窗的事；不做就少一次真实基线 |
| Q2 | 七牛要不要充 100 元升"每日 10 亿"档 | **先不充**，M1 跑通日额 1 亿再说 | 100 元属真实支出；日 1 亿已够验证链路，10 亿档等 Q1 数据出来再定 |
| Q3 | `runner/` 是否用 Node | **用，但只做 earner + 队列，状态全放 Go 侧** | Playwright 是 Go 拿不到的能力；无状态可避开 9router #987 那类原生依赖 |

---

## 5. 审批门（门 1 后硬停）

```text
📋 需求分析已存 docs/plans/2026-11-29-station-v2-gaps.md
1. ✅ 批准执行（F1–F8 全做）
2. 📝 修改（只做 M1 不做 M0 / 只做 F6+Q1 / 追加/删减某条）
3. ❌ 放弃
```

**等待明确决策——"继续"≠批准。** 未批准前只做只读调研，一行代码都不改。

---

## 6. 执行进度与剩余工作（2026-11-29 更新，供逐条过目）

### 6.1 已完成（都过全部门禁，改动未提交）

| 项 | 产物 | 门禁证据 |
|---|---|---|
| **F6** global 单号签到收敛 | `.harness/changes/fix-panel-checkin-global/` | 牙齿实跑 FAIL→回退 PASS；pre-commit 11/11 |
| **F5** 探测成本账（4/7 族 + `/metrics`） | `.harness/changes/feat-probe-ledger/` | metrics 84.6%→86.1%；边界/深度/格式化全绿 |
| **F5b** travel 7 处 + growth 8 处补账（snapshot 明确不接：零上游调用） | 同上 | `probeVal[T]`；新增/改写 2 条测试；`pre-commit -Fast` 11/11 |
| **F1** FreeSpec + 三家 preset | `.harness/changes/feat-free-spec-presets/` | 4 条测试钉住「未知键省略而非 0」与深拷贝；README 补实测日期与限制 |
| **F2（代码侧）** 403 额度语义分类固化 | `internal/upstream/quota403_test.go` | 6 条断言：403/400 + 额度语义 → `ErrHardCredit`，且不被读成 `ErrSessionDead` / `ErrAccountFault`；空体/HTML 403 仍 `ErrWafBlock` |
| **F7** 校准倍率暴露（口径已改写，见下） | `internal/server/guardrail.go` + `guardrail_factor_test.go` | `calibration_factor` 样本 <10 时省略、`calibration_need` 给出差额；clamp [0.5,2] 有断言 |

**F7 的口径改写（原计划前提不成立）**：计划写「已攒 20 条样本、12 倍低估」，实测生产
`/status` 是 `samples=0`、`est_vs_upstream=null`；且 `guardrail.go` 里 2026-11-27 的 340 条
真机样本记的是 `min=0.99 / 中位 1.04 / p90 1.08`，**没有一条低估**。所以 F7 不做「拟合倍率
改写估算」，只做「把学到的倍率暴露出来，样本不足按 unknown 省略，且**不自动作用于 gating**」
——est 是安全侧（宁高勿漏），自动缩放会让 413 边界随最近 20 条样本漂移。

### 6.2 剩余（按「挡不挡别人」排序）

| 序 | 项 | 状态 | 硬依赖 / 卡点 | 时间窗 |
|---|---|---|---|---|
| 1 | **M0 十任务测量** | 未动 | **需要真人跑 10 个真实任务**（我代不了：要你的真实需求与验收命令）；判据见 HANDOFF §8.3 | **12-02 前，只剩 11-30 / 12-01 两天** |
| 2 | **F2 真机**（七牛 lane 实测 200） | 代码侧已固化，真机未验 | **要你实名注册并给 api_key**（≈15 min，我无法代办实名） | 活动截止 11-30/12-31 两套口径 |
| 3 | **F3** 讯飞 Lane | preset 已登记，真机未验 | 同上（≈20 min，10 亿/31 天，注册即开始计时） | **额度自注册起算，早注册会白耗** |
| 4 | **F4** 智谱 Lane | preset 已登记，真机未验 | 同上（≈10 min，GLM-4.7-Flash 永久免费） | 无 |
| 5 | **F8** earner 单点验证 | 未动 | 要 `D:\nodejs24` + 一个已登录的浏览器 profile | 无 |
| — | **F5b** 三族补账（travel/growth/snapshot） | **已完成（11-30）**：travel 7 处 + growth 8 处；snapshot 零上游调用，明确不接 | 无 | — |
| — | **三家 preset 接进 `config.providers[]` 装配路径** | 未动 | 需先有 key，否则只能装配一个必失败的空 lane | 跟在 F2–F4 后面 |

### 6.3 三件需要你动手的事（我做不了的）

1. **M0 的十个任务**：给我 10 个真实小任务 + 每个的验收命令，我跑并记账；
   或者你自己跑、把每任务 credits/分钟贴回来，我算判据。
2. **两家 key**：七牛、讯飞（智谱可先不注册）。
3. **F8 的浏览器 profile**：哪个 Chrome profile 已登录 WorkBuddy。

### 6.4 我建议的执行顺序（F1/F2/F7 已在 11-29 补完，只剩这三段）

```
今天（11-30 前）  M0 十任务                    ← 唯一带硬时间窗（12-02 到期 1,845 credits）
拿到 key 后       F2 七牛 → F3 讯飞 → F4 智谱   ← 每家：装配 → 一次 200 实测 → README 记实测日期
之后             F8 earner                     ← 需已登录的 Chrome profile
```

**不建议**先做 F2–F4 的真机：没有 key 就只能写代码不能验，等于把 GWT 全变成「待实测」，
而这正是本仓最忌讳的「把未知写成完成」。preset 已就位，key 一到即接装配。

### 6.5 执行回执（2026-11-30）

- **门 2/3（编码+测试）已完成并全绿**：F1、F2 断言、F7、F5b；累计 `go test ./...` 全绿、
  `go vet` 0、`gofmt -l` 空、`check-boundaries` 0、`check-depth` 未回退、
  `pre-commit -Fast` 11/11（连跑两次）。
- **门 4（评审）**：以 `.harness/changes/*/summary.md` 三份变更记录 + 本节自检代替单独评审轮，
  未开第二轮（plan-control：同一轮修复禁止再开一轮评审）。
- **门 5（部署）未执行**：工作区有未提交改动，`deploy-prod.ps1 -Build` 会在构建前以
  `rejected-dirty-tree` 拒绝；且部署属对外可见动作，未获授权不动生产 7863。
- **卡点（需要你）**：M0 十个真实任务（12-02 截止）、七牛/讯飞 key、F8 的已登录 Chrome profile。