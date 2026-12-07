# PLAN — 第三类（逆向网页/账号池）能不能搬进 YG（门 1，2026-12-05）

> 结论先行：**不能照搬 gpt4free，一行代码都不建议抄。** 能学的是它的三个结构，不是它的实现。
> 本轮仍为零代码，门 1 产物。

## 1. 照搬的三个硬阻断（都可核验，不是口味问题）

| # | 阻断 | 证据 | 后果 |
|---|---|---|---|
| B1 | **许可证不兼容** | gpt4free 是 **GPLv3**（PyPI `g4f` 页面明示）；YG 是 MIT | 抄进 MIT 仓库 = 整个 YG 必须按 GPLv3 分发，闭源/商用路径全断。这不是"注意一下"，是许可证传染 |
| B2 | **形态不兼容** | g4f 是 Python + 每个站点一个 provider 类 + `curl_cffi` 类 TLS 指纹伪装 | YG 是单二进制、零 Python、直接依赖个位数。搬进来等于把 300 个易碎 scraper 变成你的维护债，与"单二进制零依赖"定位直接对冲 |
| B3 | **红线相邻** | YG 的 R8 明确保护上游报文/UA 指纹不动 | g4f 的核心资产恰恰是"伪装成官方客户端"。这套东西一旦与 CodeBuddy 出站共用进程/出口，会把风控从"这个号"扩大到"这个 IP 上所有号" —— 你养的是账号，赔不起 |

补一条事实：g4f 自己把项目定位为 PoC（PyPI 早期说明原文 "serves as a PoC"），它的 provider 存活周期以周计。这不是可以长期挂着跑的架构。

## 2. 能学的三个结构（不涉及它的代码）

| g4f 的做法 | 可迁移的抽象 | YG 现状 | 落地形态 |
|---|---|---|---|
| 每个 provider 一个类，声明 `working / supports_stream / needs_auth` | **provider 自描述 + 运行态** | `internal/provider.Descriptor` 已有 kind/preset/models/Free | 加 `state`（healthy/cooldown/unknown）与 `auth_kind`（api_key/cookie/session），即 F8 的延伸 |
| 会话失效即换号（cookie jar + 401 检测） | **凭证生命周期**：失效 → 冷却 → 重新授权 | 账号池已有 401/402/429 冷却，但**只认 api_key 型凭证** | 新增 `auth.kind=cookie`，凭证从 `auths/*.json` 的 cookie 读，失效走同一套冷却 |
| 定时测活，`working=false` 的不进路由 | **可用性即路由输入** | 探测是离线文件（ProbeFile），不参与选号 | 即 F10，把 `free/working` 三值接进 auto 排序 |

一句话：**你真正缺的不是"逆向能力"，是"凭证类型只有 api_key 这一种"。** 十个账号渠道 = 十份凭证 + 轮换 + 保活 + 冷却，这四件你已经有 3.5 件。

## 3. 建议的形态：通用 web-session 车道（F13）

不内置任何站点的逆向实现，只提供**用户自带会话**的容器：

- `providers[].kind = web_session`，凭证 = `{cookies, headers_allowlist, base_url, model_map}`，由用户自己填（他们自己的账号）。
- 网关只做四件事：凭证池与轮换（复用 F9）、会话失效检测（401/403/登录页特征）、冷却与半开（复用 F8）、OpenAI/Anthropic 协议 ↔ 该会话接口的**声明式**映射（JSONPath 风格字段映射，不写站点特定代码）。
- 明确不做：内置站点适配器、指纹伪装、验证码处理、代理池。这三样是 g4f 的护城河，也是它的死因。

### GWT
1. Given 配一个 `kind=web_session` 的 provider（指向本地 fake server，返回非标准 JSON），When 打 `/v1/chat/completions`，Then 200 且 `choices[0].message.content` 等于 fake server 里 `data.reply` 字段（声明式映射生效）。
2. Given fake server 返回登录页 HTML（200 但非 JSON），Then 网关判定 `session_expired`，该 provider 进冷却且客户端收到 `502 upstream_error`，**不是**把 HTML 透传给客户端。
3. Given 冷却中，Then 后续 5 分钟内不出站（fake server 计数不增），到期半开放行 1 次。
4. 明确不做断言：仓库内不存在任何站点域名常量（`grep` 断言），适配器只能由用户配置产生。

成本：4h（凭证类型）+ 4h（声明式映射）+ 4h（失效检测与冷却接线）。**在 F8/F9 之后。**

## 4. 如果你要的是"现在就能用的十个渠道"

那不该进 YG 仓库，应该是**旁挂进程**：g4f / CLIProxyAPI 起在 8080，YG 的 `fallback.endpoints` 指向它。理由：

- 许可证隔离（GPL 进程边界不传染）；
- 崩了不影响养号主链路；
- YG 的 `X-YG-Route: fallback` 头已经把"这单是备用源服务的"标出来了，`realm=fallback` 也单独归因 —— **你已经有这个插座，不需要把插座焊进主板**。

## 5. 待确认

| # | 问题 | 推荐 |
|---|---|---|
| Q11 | 走 F13（自建 web_session 容器）还是旁挂（fallback 指 g4f） | **旁挂先跑**，验证"十个渠道"到底带来多少真实请求，再决定要不要 F13 |
| Q12 | 若做 F13，是否接受"零内置适配器" | **必须接受**，否则就是重写一个 g4f，且背上 GPL 与维护债 |

## 6. 审批门

📋 `docs/plans/2026-12-05-web-session-lane.md`

1. ✅ 批准（先旁挂，F13 排队）
2. 📝 修改
3. ❌ 放弃
