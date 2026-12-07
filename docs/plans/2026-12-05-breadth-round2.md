# PLAN — 广度加强第二轮：四类竞品各能偷什么（门 1 续，2026-12-05）

> 承接 `2026-12-05-breadth-competitive-analysis.md`（F1–F7：Gemini 面 + 缓存 + 模型详情 + anthropic 上游）。
> 本文只回答一件事：**四类项目里，哪几个机制能搬进 YG，且搬进来不改变 YG 是什么。**
> 仍然零代码，门 1 产物。

## 0. 先纠正三个"以为没有、其实已有"（避免重复立项）

| 能力 | 实测结论 | 出处 |
|---|---|---|
| `model=auto` 自动选档 | **已有**（2026-12-02）：极端长上下文 → glm-5.3，其余 → deepseek-v4.1-flash，附分类器微调 | `internal/server/autoroute.go:35-53` |
| 免费额度形态建模 | **已有**：`FreeSpec{reset: daily/one_shot/none, expires_at}`，七牛/讯飞/智谱三个 preset | `internal/provider/provider.go:57-134` |
| 探测账本 | **已有**：ProbeFile + `/panel/api/model_probes`（面板只读文件，**无进程内定时体检**） | `internal/panel/*` `modelProbes` |

所以"聚合免费层自动降级"这件事，**路由与降级部分你已经有了**（auto + 熔断 + fallback 级联）；缺的是**喂给它的数据新鲜度**，不是路由本身。

## 1. 四类项目 → 可迁移机制（一句话判词）

| 类别 | 它的核心机制 | YG 能偷的 | YG 不能偷的 | 原因 |
|---|---|---|---|---|
| ① 免费 API 聚合 + 自动降级 | 多 provider 健康状态机 + 冷却 | **provider/fallback 级熔断**（你现在只有账号级） | 「接 16 家免费 key」 | 你的上游是账号池，接一堆外部免费 key 会把"养号"稀释成"白嫖聚合" |
| ② 免费目录 + 一键配置 | 每日体检端点 + 生成客户端片段 | **定时体检 → 目录真相**、**配置片段中心** | 300 个端点的公共目录 | 与你无关的端点没有积分可养 |
| ③ 逆向网页额度 / 账号池转发 | OAuth 凭证多账号轮换 | **多 key/多凭证轮询**（providers 现在单 key） | 逆向网页额度、TRAE/Cline 额度套现 | 风控与 R8 相邻红线；且不是你的护城河 |
| ④ dsh 插件生态 | 一切皆插件 + capability manifest | **只借 manifest 口径**（能力三值已做） | 插件运行时、Cordis 生态 | 你是单二进制，不做宿主 |

## 2. 新增功能点 F8–F12（接 F1–F7 编号）

### F8 · provider / fallback 端点健康状态机（4h）
现状证据：`handler_provider.go:76-90` 失败只 `return false` 换号，**provider 自身无冷却**；`fallback.endpoints` 按序尝试，**无状态**——坏源每个请求都要撞一次。
- GWT-1：某 provider 连续 3 次 5xx 后，`/status` 该 provider `state=cooldown` 且 `cooldown_until` 非空；此后 5 分钟内该 provider 的请求**不发起出站**（fake upstream 计数不增）。
- GWT-2：冷却到期后放行 **1 次**试探（half-open），成功 → `state=healthy` 且计数清零；失败 → 冷却时长翻倍（封顶 2h）。
- GWT-3：熔断不改变客户端可见错误码语义（池空仍 `no_healthy_account`，不新增错误类型）。

### F9 · `providers[].api_keys[]` 多凭证轮询（4h）
现状证据：`cmd/server/config.go:492` 单 `APIKey` 字段。
- GWT-1：配 3 个 key，连发 6 次 → 出站 `Authorization` 依次覆盖 3 个 key（fake upstream 记录序列），第 4 次回到第 1 个。
- GWT-2：key A 返回 401 → A 进冷却，后续请求跳过 A 用 B；A 冷却结束后重新参与。
- GWT-3：旧配置（单 `api_key`）零回归，`api_keys` 与 `api_key` 同时存在时 fail fast（双真相源）。

### F10 · 免费车道自动体检 + 目录暴露（4h + 4h）★推荐先做
现状证据：`/v1/models` 只输出能力三值（`supports_images/reasoning/tool_call`，`models_handler.go:335-347`），**不输出是否免费、成本档位、额度重置形态**；`FreeSpec` 是静态数据，没有"现在还剩多少"。
- GWT-1（体检）：`probe.enabled=true` 后按 `probe.interval`（默认 6h）对每个模型发 1 次最小请求，结果写 ProbeFile；连续 2 轮 `×0` → 该模型 `free=true`，否则 `free=false`，失败 → `free=unknown`（三值，不许 `!free` 判否）。
- GWT-2（暴露）：`GET /v1/models` 每条新增 `free`（true/false/字段缺失=未知）与 `reset_kind`（daily/one_shot/none/缺失）；不影响既有字段。
- GWT-3（成本核算）：体检消耗 credits 记入 `realm=probe` 独立归因，不污染账号的选号权重（否则体检把自己养成收费号）。
- 为什么这是最高价值：把 `model_costs` 的 tier 从 **inference（少量样本外推）升级为 observation（每 6h 实测）**，直接落实 AGENTS.md 的四态纪律。

### F11 · 客户端配置片段中心（4h）
现状证据：面板建 Key 后只给 OpenAI / Anthropic 两段 + `yg-gateway-import.env`（README:238）。
- GWT-1：Key 详情页给出 6 份可直接粘贴的片段：Claude Code `settings.json`、Codex `config.toml`、Gemini CLI（待 F1 落地）、Cursor、Cline、Continue；每份含 `base_url`/`api_key`/`model=auto`。
- GWT-2：片段里的 key 只在该次创建后可见，二次进入显示 `••••` + 「重新生成」；页面不落明文（R1）。
- GWT-3：每份片段带一个「复制」按钮 + 一个二维码（手机端 OpenWebUI 扫码用）。

### F12 · agent 可编程治理面（6h，3 个只读端点）
动机：dsh/Claude Code 这类 agent 现在只能"打到 429 才知道额度没了"。OpenRouter 有 `/credits`、`/generation?id=`，你没有。
- GWT-1：`GET /v1/credits` → `{"balance": <积分>, "monthly_token_remaining": <按 key>, "reset_at": <RFC3339>}`；数据源必须是现有 `usage` + 账号余额，不新增埋点。
- GWT-2：每个成功响应带 `X-YG-Remaining-Tokens`（该 key 本月剩余；无配额则不带头 —— 缺头 = 未知，不是 0）。
- GWT-3：`GET /v1/generations/{id}` 回查单次请求：`model / route / realm / prompt_tokens / completion_tokens / credits / degraded`，id 来自响应头 `X-YG-Request-Id`；查不到 → 404，不返回空对象。
- 边界：只读，不提供"设置预算"写接口（那是计费平台）。

## 3. 明确不做（第二轮补充）

| 不做 | 依据 |
|---|---|
| 逆向网页额度（gpt4free 路线） | 与 R8 相邻（伪造客户端指纹），且一旦上游改版就是长期维护债；你的账号池已有正路额度 |
| dsh 插件 / Cordis 运行时 | 单二进制定位冲突；只借 manifest 口径（已做） |
| 公共 300 端点目录 | 与"养号"无关，属于别人的产品 |
| 图片/音频端点（New API 已有） | 上游无能力，做了是空壳（grep 0 命中） |
| 计费/兑换码/用户系统 | 已是明确红线（AGENTS.md「不是什么」） |

## 3.5 第三轮：OFM 与 freellm 目录各能借什么（2026-12-05 补，读过 README 原文）

两个源：`Ebony-Vinyl/dsh-our-free-model`（OFM，MIT、零依赖、dsh 插件）、
`open-free-llm-api/awesome-freellm-apis`（目录仓库，数据每日从 freellm.net 同步，23 家 / 293+ 模型）。

**一条关键证据**：OFM 的"十个账号渠道"是**旁挂**——各渠道自带的本地 OpenAI 网关（默认 `127.0.0.1:8326`）原样挂载，插件不自己逆向网页额度。这印证了上一轮结论：十个渠道的正确形态是进程边界外挂，不是焊进主板。

### F14 · 请求前 `tool_result` 压缩（4h MVP / 8h 全量）★本轮最高价值
OFM 的 RTK：请求发出前就地重写 `tool_result`（git diff/status/log、grep、find、ls、tree、构建日志、重复行），实测 40 KB `git diff` 去掉 90% 字节，模型仍能就它作答。
你这边省的不是带宽，是**积分**——coding agent 的 tool 输出就是 token 大头，而这正好是养号目标。
- GWT-1：一条含 40 KB `git diff` 的请求，开启后出站 body 该段字节降 ≥60%，且 3 条固定任务里模型仍引用 diff 关键行。
- GWT-2：工具**报错**结果、小于下限的内容、压缩后更大的结果一律原样放行（幂等、永不劣化）。
- 边界：只改 body 内容，不碰任何上游协议字段（R8 不动）。

### F15 · 免费车道独立冷却 + 判定矩阵收紧（4h）
OFM 有两处比你细：① 上游按**出口 IP** 计免费配额，一次真实 429 即开窗（`Retry-After` 缺省 6h），窗口内**本地直接拒绝、不再向墙上送**；② 判定矩阵——`Model is unavailable` / 404 = 判死；5xx / 429 / 超时 / 断网 = **保持可达**（不是模型的错）；地区拦截单列 region-limited。
- GWT-1：免费模型返回 429 且无 `Retry-After`，Then 该模型进 6h 冷却，后续请求 0 出站（fake upstream 计数不增）。
- GWT-2：同一模型返回 500，Then **不**进冷却、仍可被选中；返回 404 `model_not_found`，Then 进冷却并标 `unavailable`。

### F16 · `combo:<name>` 命名降级链（4h）
你现在只有 `fallback.endpoints` 按序级联，客户端看到的是同一个模型名。OFM 把它做成虚拟模型：`combo:fast` = 一条链，`fallback` 从链首、`round-robin` 轮换起点并连续 N 轮粘滞。
- GWT：`/v1/models` 出现 `combo:fast`；按链序尝试；全链失败返回**链上最后一个错误原文**，不是笼统 503。

### F17 · `FreeSpec` 补 `rate_limit` 与 `requires_card`（4h）
freellm 的 schema 比你细：`credit model`（permanent / renewable / one-time）、`requires_card`、`rpm / rpd / tpd`。你的 `FreeSpec` 只有 `reset_kind` + `expires_at`。
- GWT：配 `rpd=200` 的 provider，当日第 201 次在网关侧 429（不出站），归因与上游真实 429 分开（`realm=local_quota`）。

### 明确不借（评估过）

| 项 | 理由 |
|---|---|
| `traceparent` / `b3` / 通配 `accept` 对齐官方客户端 | OFM 用它伪装成官方客户端——正是 R8 保护的东西，抄了等于把风控引向你所有号 |
| channel-pack / WASM 引擎 / 插件市场沙箱 | MIT 但工程面巨大，与单二进制定位冲突；渠道该旁挂 |
| EAC 渠道（点 Star 解锁） | 营销机制，不是能力 |
| 公告中心 / 13 页毛玻璃 UI | 外观债，不是广度 |
| 公共 300 端点目录本体 | 与养号无关；只借 schema（F17），不搬数据 |

## 4. 价值/成本排序（含第三轮）

| 项 | 护城河契合 | 成本 | 可验证性 | 排序 |
|---|---|---|---|---|
| F14 tool_result 压缩 | ★★★（直接省积分） | 8h | 高（字节 + 3 任务） | 1 |
| F10 免费体检 + 目录 | ★★★（养号） | 8h | 高（有 ×0 判定） | 2 |
| F8 provider 熔断 | ★★（可靠性） | 4h | 高（fake upstream 计数） | 3 |
| F15 判定矩阵 + 免费道冷却 | ★★（可靠性） | 4h | 高 | 4 |
| F12 agent 治理面 | ★★★（agent 网关） | 6h | 中（需 reqlog id 稳定） | 5 |
| F16 combo 链 | ★★（客户端体验） | 4h | 高 | 6 |
| F11 配置片段中心 | ★（拉新） | 4h | 高（UI 断言） | 7 |
| F17 FreeSpec 扩 rate_limit | ★★（预算准确） | 4h | 高 | 8 |
| F9 多 key 轮询 | ★★（可靠性） | 4h | 高 | 9（等真实需求） |

## 5. 排期（与第一轮合并后）

| 块 | 内容 |
|---|---|
| D1 | F6（模型详情，2h）+ F1（Gemini 发现面，4h） |
| D2 | F2 + F3（Gemini 非流式/流式） |
| D3 | F10-1 体检（4h）→ F10-2 目录暴露（4h） |
| D4 | F8（4h）+ F11（4h） |
| D5 | F4 缓存影子（4h）→ 出命中率报告再定 F5 |
| D6 | F12（6h） |

## 6. 承重墙与红线（增量）

- F8/F9 只动 `internal/provider` 与 `handler_provider.go` / `handler_fallback.go` 的状态层，**不动** `internal/pool` 的账号选号与冷却（两套熔断不得混用，否则"账号坏了"和"上游坏了"分不清）。
- F10 的体检请求走 `internal/upstream` 收口（R6），不得新增直连。
- F10 的 `free` 必须三值；`false` 只能是**实测到收费**，失败一律 `unknown`（AGENTS.md 否定性断言纪律）。
- F12 端点全部 `withAuth` + 只读限流；`X-YG-Request-Id` 不得含账号 UID 明文（R2）。

## 7. 待确认（接 Q5 继续编号）

| # | 问题 | 推荐 | 理由 |
|---|---|---|---|
| Q6 | 体检频率 6h 是否太贵 | **6h 起，按 credits 实测再调**；单次最小请求记为 `realm=probe` | 17 个模型 × 4 次/天 ≈ 68 次，成本可测后再定 |
| Q7 | F10 的 `free` 是否影响选号 | **只影响 `/v1/models` 展示与 auto 的"免费优先"排序，不改选号权重** | 选号改权重要走 ADR，风险大 |
| Q8 | F12 的 `X-YG-Remaining-Tokens` 是否默认开 | **默认开**（无配额不带头） | 头很小，agent 收益大 |
| Q9 | F11 是否要求 F1 先落地 | **不要求**：先给 5 份，Gemini 那份 F1 后补 | 别让交付被依赖卡住 |
| Q10 | F9 现在做还是等 | **等**，除非你手上有第二个 provider key | 无真实需求的广度是负债 |
| Q13 | F14 压缩默认开还是关 | **默认关，先 shadow 出节省率再开** | 改 body 有正确性风险，先量化再默认 |
| Q14 | F14 是否覆盖 `reasoning_content` / 历史 tool_call 参数 | **不覆盖**，只压 `tool_result` / `role:tool` | 压缩思考与参数会改模型行为 |

## 8. 审批门

📋 第二轮需求分析已存 `docs/plans/2026-12-05-breadth-round2.md`

1. ✅ 批准执行（F10 → F8 → F12，其余排队）
2. 📝 修改（指出改哪条 F / Q）
3. ❌ 放弃

等待明确决策——「继续」≠ 批准。
