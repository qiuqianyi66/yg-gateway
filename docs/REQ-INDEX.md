# REQ 索引（需求验收档案导航）

> [`prd/`](prd) 目录下每个 `REQ-*.md` 是**一次性需求 + Given-When-Then 验收记录**，属治理
> 历史资产，落地后不改写、不删除（该目录命名被 `check-harness` 限定为只能放 `REQ-*.md`，
> 故本索引导出到 `docs/` 根）。本文件只做**导航与状态归类**，不复制 REQ 内容。
>
> **状态权威**：[`roadmap/ROADMAP-prd-v3-2026-10-25.md`](roadmap/ROADMAP-prd-v3-2026-10-25.md)
> ＋ [`归档精化-2026-11-13.md`](归档精化-2026-11-13.md)（v2 路线图已归档清理，结论见该文 §一）；
> 事实以代码 + `git log` 为准；本表「状态/落点」均有 commit 或在仓产物实证，未核实不写「已完成」。
> 最近核对：2026-11-25（本地 main；本轮补登 9 份，落点见各行）。

图例：✅ 已落地（合入 main 且在仓可验） · 🟡 主体落地/frontmatter 仍标待终审 · ⛔ 明确不做或阻塞

---

## A. 产品与架构 PRD（2026-10 上中旬总纲）

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [multi-api-key-2026-10-11](prd/REQ-yg-gateway-multi-api-key-2026-10-11.md) | 多 API Key 派发（v2） | ✅ frontmatter 自述已完成，T0~T7 + 终审 6 项已合并 |
| [panel-key-management-2026-10-11](prd/REQ-yg-gateway-panel-key-management-2026-10-11.md) | 面板 Key 管理页（v1） | ✅ 卡片+弹窗，已合并 main |
| [panel-spec-2026-10-11](prd/REQ-yg-gateway-panel-spec-2026-10-11.md) | 面板体验与工程规范 | 🟡 主体已落地（前端 P0 多项带测试）；frontmatter 仍「待确认」 |
| [security-hardening-2026-10-11](prd/REQ-yg-gateway-security-hardening-2026-10-11.md) | 入站边界与路由安全加固 | 🟡 主体已落地（ACL/body 上限/XFF/常量时间比较）；frontmatter 仍「待确认」 |
| [architecture-foundation-evidence-2026-10-15](prd/REQ-yg-gateway-architecture-foundation-evidence-2026-10-15.md) | 架构地基 + Evidence/Unknown 语义 | 🟡 核心落地：`internal/evidence`、`internal/unknown` 在仓 |
| [hotpath-optimization-2026-10-14](prd/REQ-yg-gateway-hotpath-optimization-2026-10-14.md) | 热路径优化轮 | ✅ 已授权实施（去重解析/降锁/环形缓冲等，见 `73911e4`） |
| [deep-optimization-2026-10-12](prd/REQ-yg-gateway-deep-optimization-2026-10-12.md) | 深度优化轮（F-101/103/2xx/3xx） | ✅ F 项逐条 git 实证回填，含选号去写锁 `387c936`、hasImage 惰性化 `73911e4` |

## B. 计量 / usage 语义（四态纪律）

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [usage-unknown-admission-2026-10-16](prd/REQ-usage-unknown-admission-2026-10-16.md) | unknown 不得冒充 0（写台账准入） | ✅ P1~P4 落地（ADR-007） |
| [usage-bucket-cap-2026-10-20](prd/REQ-usage-bucket-cap-2026-10-20.md) | usage 桶数硬上限（修无界增长） | ✅ 在仓（Rollup/桶 cap 实证） |
| [usage-incremental-2026-10-22](prd/REQ-usage-incremental-2026-10-22.md) | Snapshot COW 读路径 + 增量 WAL（R-205） | ✅ `0dd9f02` / 合并 `16063ef`（ADR-016） |
| [f5-metric-counter-2026-10-20](prd/REQ-f5-metric-counter-2026-10-20.md) | F5 度量计数器（消解 token unknown） | ✅ `d4bf9b2`，`/status` 透出 task_metrics |
| [openrouter-savings-display-2026-10-22](prd/REQ-openrouter-savings-display-2026-10-22.md) | OpenRouter 费率折算面板三值化（R-106） | ✅ 分支 `e269633` / 合并 `581b2d5` |

## C. 工程治理 / CI / 部署 / 面板（2026-10 中后旬批次）

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [deploy-prod-script-2026-10-16](prd/REQ-deploy-prod-script-2026-10-16.md) | 换版固化为 `scripts/deploy-prod.ps1` | ✅ 脚本 + 备份/回滚/冒烟在仓 |
| [deploy-launcher-cleanup-2026-10-17](prd/REQ-deploy-launcher-cleanup-2026-10-17.md) | 回收 launcher，失败换版不留孤儿 | ✅ deploy-prod 内含；排练 `deploy-prod.rehearsal.ps1` 在 |
| [ci-gate-base-2026-10-17](prd/REQ-ci-gate-base-2026-10-17.md) | CI gate 差分基准覆盖整次推送 | ✅ `.github/workflows/gate.yml` 解析 before/base |
| [image-buildplatform-2026-10-17](prd/REQ-image-buildplatform-2026-10-17.md) | 镜像阶段挪到 BUILDPLATFORM | ✅ `Dockerfile:9/10/16` |
| [necessity-stage-and-frontend-ratchet-2026-10-17](prd/REQ-necessity-stage-and-frontend-ratchet-2026-10-17.md) | 阶段 0 必要性入规范 + 前端体量棘轮 | ✅ `check-req-necessity.ps1` + 前端行数棘轮 |
| [precommit-single-test-and-doc-debt-2026-10-17](prd/REQ-precommit-single-test-and-doc-debt-2026-10-17.md) | 全量测试只跑一次 + 覆盖率口径 + 文档债 | ✅ pre-commit 复用单份 cover |
| [harness-engineering-2026-10-19](prd/REQ-harness-engineering-2026-10-19.md) | harness 治理层工程化 | ✅ 多项落地（F1 检项/ADR 编号/F5 组等，见其 §八跟踪） |
| [apikey-normalized-dup-2026-10-17](prd/REQ-apikey-normalized-dup-2026-10-17.md) | 顶层 api_key 与多 Key 同口径查重 | ✅ 随多 Key 落地 |
| [tasks-met-unclaimed-claim-2026-10-18](prd/REQ-tasks-met-unclaimed-claim-2026-10-18.md) | 「达标未领」统一为「去领奖」 | ✅ 面板 claim 入口在 |
| [nightchat-last-sleep](prd/REQ-nightchat-last-sleep.md) | 夜猫子末次对话后不空等 4s | ✅ 见 REQ 内验收（B4a） |

## D. PRD v2 路线图项（2026-10-22，七分支全部合入）

> 对账明细与 ADR 编号定案见 [归档精化 §一](归档精化-2026-11-13.md)（原 v2 路线图 §10，已归档）；ADR-013~016。

| REQ | 主题（编号） | 状态 / 落点 |
|---|---|---|
| [f101-panel-acl-notice-2026-10-22](prd/REQ-f101-panel-acl-notice-2026-10-22.md) | F-101 面板显式提示（R-101，P0） | ✅ `e269633` / `581b2d5` |
| [key-ip-whitelist-2026-10-22](prd/REQ-key-ip-whitelist-2026-10-22.md) | Key 级源 IP 白名单（R-108） | ✅ `5f222a2` / `e30b40d`（ADR-013；config 驱动，面板 UI 待后续） |
| [protocol-drift-2026-10-22](prd/REQ-protocol-drift-2026-10-22.md) | 上游协议漂移观测（R-102，P1） | ✅ `009f724` / `f0ecf44`（ADR-014；仅观测层） |
| [multiupstream-template-2026-10-22](prd/REQ-multiupstream-template-2026-10-22.md) | 多上游接入模板 + fallback 级联（R-107） | ✅ 同 protocol-drift 分支（ADR-015） |
| [split-client-2026-10-22](prd/REQ-split-client-2026-10-22.md) | 拆 `upstream/client.go`（R-201） | ✅ `b85ea96` / `2738a3a` |
| [split-handler-2026-10-22](prd/REQ-split-handler-2026-10-22.md) | 拆 `server/handler.go`（R-202） | ✅ `955790f` |
| [split-autotask-2026-10-22](prd/REQ-split-autotask-2026-10-22.md) | 拆 `panel/autotask.go`（R-203） | ✅ `137b711` / `eb9bb05` |

---

## E. 2026-11 批次（2026-11-16 补登；此前索引缺 7 份）

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [ban-risk-reduction-2026-11-02](prd/REQ-yg-gateway-ban-risk-reduction-2026-11-02.md) | 降风控面（节流/指纹/行为收敛） | ✅ `.harness/changes/2026-11-02-ban-risk-reduction` |
| [code-reuse-2026-11-02](prd/REQ-yg-gateway-code-reuse-2026-11-02.md) | 复用工具箱（去重复实现） | ✅ `.harness/changes/2026-11-02-code-reuse-toolkit` |
| [gamify-p0-2026-11-03](prd/REQ-yg-gateway-gamify-p0-2026-11-03.md) | 游戏化 P0（能量/连击骨架） | ✅ `.harness/changes/gamify-p0`（视觉验收待 GUI，见待办） |
| [gamify-p1-2026-11-03](prd/REQ-yg-gateway-gamify-p1-2026-11-03.md) | 游戏化 P1 | ✅ `.harness/changes/gamify-p1`（视觉验收待 GUI，见待办） |
| [chatpaths-404-panic-2026-11-04](prd/REQ-yg-gateway-chatpaths-404-panic-2026-11-04.md) | 聊天路径 404/panic 收口 | ✅ `.harness/changes/2026-11-04-chatpaths-404-panic` |
| [p1-panel-authz-dedup-2026-11-04](prd/REQ-yg-gateway-p1-panel-authz-dedup-2026-11-04.md) | 面板鉴权去重（P1） | ✅ `.harness/changes/2026-11-04-p1-panel-authz-dedup` |
| [rpm-hardgate-2026-11-04](prd/REQ-yg-gateway-rpm-hardgate-2026-11-04.md) | RPM 硬闸（RoundTripper） | ✅ `081e200`（ADR-020） |

---

## F. 2026-11-25 补登（此前索引缺 9 份）

> 2026-11-25 按 `docs/prd/REQ-*.md` 全量对账后补登。状态以代码 + `git log` 实证，
> 不照抄 REQ frontmatter 里可能过期的自述；不可解析的 summary sha 按实际提交记。

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [agent-profile-ui-2026-10-29](prd/REQ-agent-profile-ui-2026-10-29.md) | 面板 agent 流量画像 UI（V3-10/R5） | ✅ `e330cb6` + `internal/panel/agent_profile.go` 在仓（summary 的 5802b8b/4f4d2d3 不可解析，按实际提交记） |
| [cache-key-session-fallback-2026-10-29](prd/REQ-cache-key-session-fallback-2026-10-29.md) | 无会话标识时缓存键回退内容派生 | ✅ `ad06712`；随 v2.3.0 上生产（change summary 仍写“待部署”，以 tag `v2.3.0` 为准） |
| [cost-tier-confidence-2026-11-21](prd/REQ-cost-tier-confidence-2026-11-21.md) | 成本 tier 置信度（单条 credit=0 不判免费） | ✅ `daeb559`（2026-11-21 生产换版；见 `2026-11-21-final-batch-staticcheck-cost-layout`） |
| [entry-body-shape-2026-11-19](prd/REQ-entry-body-shape-2026-11-19.md) | 入口 body 形状守卫（null/[]/标量 → 400） | ✅ `c6b6eb7`；随 `daeb559` 上生产 |
| [pick-provenance-2026-10-25](prd/REQ-pick-provenance-2026-10-25.md) | 选号决策溯源（Status.PickReason） | 🟡 主体落地 `d3fbef7`；请求级归档/面板展示待 app.js 解锁 |
| [pool-failure-window-2026-10-30](prd/REQ-pool-failure-window-2026-10-30.md) | 账号级故障窗（P0-2） | ✅ `dc196ab`；随 v2.3.0 上生产（change summary 仍写“待部署”，同上） |
| [prompt-null-panic-2026-11-19](prd/REQ-prompt-null-panic-2026-11-19.md) | `null` 请求体不得打死连接 | ✅ `b4f3823`；随 `daeb559` 上生产 |
| [upstream-nilmap-panic-2026-11-19](prd/REQ-upstream-nilmap-panic-2026-11-19.md) | 上游 nil map 根因修复 | ✅ `3b72ddc`；随 `daeb559` 上生产 |
| [fallback-degrade-visibility-2026-11-25](prd/REQ-fallback-degrade-visibility-2026-11-25.md) | 备用源降级对客户端可见（X-YG-* 头） | ✅ `0f99c0a` 已推送 main；2026-11-25 生产换版（exe `5CFBE172`、回归 14/0）；独立复审待另一只读会话 |

---

## G. 2026-11-28（免费额度重定位）

| REQ | 主题 | 状态 / 落点 |
|---|---|---|
| [free-quota-first-2026-11-28](prd/REQ-free-quota-first-2026-11-28.md) | 免费额度一等公民（产品重定位与需求分析） | 🟡 定位层已被 station-v2 取代；保留为额度层实现契约 |
| [compute-station-2026-11-28](prd/REQ-compute-station-2026-11-28.md) | 个人算力工作站（领→接→管→跑→证 闭环） | 🟡 已被 station-v2 取代；保留为 M1–M6 模块附录 |
| [station-v2-2026-11-28](prd/REQ-station-v2-2026-11-28.md) | agent 办不到的那一层（七缺口 G1–G7 + 供给/任务台/三平面） | 🟢 **唯一权威 PRD**（v2.1 2026-11-29 重定位）；门 1 计划 `plans/2026-11-29-station-v2-gaps.md` **待批准** |

---

## 待办 / 不做（不在本索引「已落地」内）

- [reqlog-kind-2026-10-26](prd/REQ-reqlog-kind-2026-10-26.md)：reqlog 加 kind 维度
  （ROADMAP v3 V3-8）——**已落地（2026-10-26）**：`Event.Kind` 封闭词表
  chat/probe/farming + 归档精确过滤 + `/panel/api/request_logs` kind 参数；
  缺失=未知（历史行三值兼容）。probe/farming 为占位词表值（这两类流量目前
  直连 upstream 不经 reqlog）。V3-10 agent 流量画像的地基。
- **V3-10 agent 流量画像**（[REQ-agent-traffic-profile-2026-10-26](prd/REQ-agent-traffic-profile-2026-10-26.md)
  在仓）——**已落地（2026-10-26，`f3385f4`）**：reqlog.Event 加 `session_fp`（会话键盐哈希）+
  `agent_kind`（UA 闭词表），`/status` 出 `agent_profile` 聚合块（by_agent/top_sessions，
  键缺失=未观测）；面板 UI 已落地（`e330cb6` + `internal/panel/agent_profile.go`，
  REQ-agent-profile-ui-2026-10-29），原「面板 UI 待 V3-6 解锁，未做」表述已过期。
- **V3-13 README 三护城河**（[REQ-readme-three-moats-2026-10-26](prd/REQ-readme-three-moats-2026-10-26.md)
  在仓）——**已落地（2026-10-26，`cbf1399` + `bde24a4`）**：三护城河小节 + Magpie/CC
  Switch 配合章节；同类现状措辞按 magpie 八维对比实证，禁「唯一/首家」类词。
- **V3-1 count_tokens / V3-2 key 级用量告警**——**已落地（2026-10-26，`a07727c`）**：
  `/v1/messages/count_tokens` 启发式估算（derivation 标注）+ `api_keys[].usage_alert_threshold`
  阈值告警（只告警不拦截）。**无独立 REQ**（P0 轮执行期债，范围见 ROADMAP §三）；
  count_tokens 精度回填 = unknown（requires: 一次带对照的真机调用，用户约束不发起）。
- **V3-7 opsagent 规则心跳（canary）**——**已落地（2026-10-26，`4931e4b`）**：
  CanaryRound 合成观察自检（规则静默死亡运行态探测）。**无独立 REQ**（同上，范围见
  ROADMAP §三 V3-7）。
- [routing-improvements-2026-10-25](prd/REQ-routing-improvements-2026-10-25.md)：选号路由改进——
  **主体落地（2026-10-25）**：P1 credit_floor 软带（带内 ×0.5 降权 + pickReason softband，
  带宽按实测扣费定义）+ P2 近期用量衰减因子（1h 半衰期 token 账，`pool.recent_usage_factor`
  默认关）。来源：magpie 源码深读 + 实跑（reference/magpie-deep-read §五/§七）。
- [growth-package-split-2026-10-24](prd/REQ-growth-package-split-2026-10-24.md)：upstream 拆出
  growth 域子包——**立项待执行（等条件）**，耦合事实与候选方案已记录，解锁动作见文末。
- [structured-output-2026-10-24](prd/REQ-structured-output-2026-10-24.md)：response_format
  结构化输出——**P1 + P2 已落地（2026-10-28）**：P1 锚定透传（payload_passthrough_test.go）；
  P2 真机一发实测**上游认 `json_object`**（observation：deepseek-v4-flash 返回合法 JSON
  `{"ok": true}`，证据见 `.harness/changes/2026-10-28-structured-output-p2/`）；决策=文档化，
  README 能力表已对齐；其余模型与 `json_schema` 形态未测 = unknown。
- [responses-endpoint-2026-10-28](prd/REQ-responses-endpoint-2026-10-28.md)：/v1/responses
  端点——**已落地（2026-10-28）**：转换A/B 复用 chat 管线（路由 `POST /v1/responses` +
  outProto 分支 + 流式帧转译，upstream 零改动）；8 个协议级/端到端测试全绿（见
  `.harness/changes/2026-10-28-responses-endpoint/`）；真机 Codex 验证 = unknown
  （解锁动作②，需客户端环境）。
- [pace-pick-2026-10-28](prd/REQ-pace-pick-2026-10-28.md)：pace 选号模式——**已落地
  （2026-10-28）**：`pool.pace_mode`（默认关）；快过期加成从常量 ×2 平滑为按
  「每小时剩余额度」相对池级中位分档（[1,2]，半中位以下不加成）；4 个专项测试全绿
  （见 `.harness/changes/2026-10-28-pace-pick-f9/`）；生产开启待人工决策（解锁动作②）。
- [key-rpm-visualization-2026-10-28](prd/REQ-key-rpm-visualization-2026-10-28.md)：key RPM
  实况可视化——**已落地（2026-10-28）**：keyRPMGuard 单计数器 record+allow 拆分（含被
  429 的也计数）+ 12 分钟历史桶；overview 经 `KeyRPMStats` 回调透出 key_rpm（未接线=未
  观测省略）；面板 Key 卡片 RPM 实况槽（当前/限额 + 纯 CSS 迷你曲线，5s 轮询就地刷新）。
  5 个专项测试 + panel 透出三态 + 前端特征守护全绿（见
  `.harness/changes/2026-10-28-key-rpm-visualization-f6/`）。
- [trends-2026-10-29](prd/REQ-trends-2026-10-29.md)：时间序列证据聚合——**已落地
  （2026-10-29）**：reqlog `AggregateDaily` 纯函数按天聚合 + `ReadAll` 全量读取（无 1000
  条截断）；`/panel/api/trends` 叠加账号现态（健康度/到期批次，R1 不含凭证）；面板用量
  视图「时间序列证据」双轴 SVG 图 + 账号现态表，四态纪律（0 请求天 = 无观测、从未成功 =
  unknown）。trends.js 自包含 IIFE（对齐 opsagent.js，app.js 冻结棘轮不再膨胀）；拆分后
  maxFrontendLines 4378→4317、panel.go 971 行（见 `.harness/changes/2026-10-29-trends/`）。
- [snapshot-2026-10-29](prd/REQ-snapshot-2026-10-29.md)：账号现态每日快照——**已落地
  （2026-10-29）**：scheduler taskSnapshot 每日 03:00 落盘 `Pool.List()` 全量现态到
  `snapshots/YYYY-MM-DD.json`（原子写、R1 无凭证、目录容错）；历史存活/到期曲线的数据
  地基，本版只落盘不消费（unknown + requires 快照积累）。4 个专项测试全绿（见
  `.harness/changes/2026-10-29-snapshot/`）。
- [benchmark-2026-10-29](prd/REQ-benchmark-2026-10-29.md)：网关级 benchmark——
  **已落地（2026-10-29）**：三项可验证指标（M1 选号到期偏置 / M2 池健康度 /
  M3 路由成功率），纯函数 `internal/bench` 零出站零付费，四态标注 + 样本数，
  不硬对标 GAIA（量纲不同）；`cmd/bench` CLI 读 reqlog 归档 + 最新快照输出
  JSON。6 测试全绿；生产实跑 2427 事件/7 天窗口（M2 0.6、M3 各模型分桶，
  M1 unknown 待快照部署）。面板摘要行（G4）暂缓（见
  `.harness/changes/2026-10-29-benchmark/`）。
- [opsagent-2026-10-24](prd/REQ-opsagent-2026-10-24.md)：网关内置运维 agent——
  **MVP 已落地（2026-10-24，默认 off）**：观察-建议闭环 + unknown/evidence 复用 +
  动作白名单护栏（ADR-017）；后续阶段（面板集成 / cost-explore 白名单开放）见 REQ §解锁动作。
- **F-102** 新一轮安全审计结论：阻塞在外部输入。
- **ROADMAP §9 记录在案（本期不做）**：面板多语言/主题、重置密钥自定义、redisstore 消费风格、
  全局开关隔离、其余 oversize 文件（sse/panel/config.go）拆分、Key-IP 白名单面板 UI。
- **生产版本**：仓库 main 已含上述功能；2026-11-25 已换版 `fallback-degrade-visibility`（exe `5CFBE172`，备份 `293CCF31`，health 2/4，回归 14 PASS / 0 FAIL）。换版一律走 deploy-prod，现场以报告 JSON 为准。
