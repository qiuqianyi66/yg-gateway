# 十渠道旁挂接入手册（D1 前期工作，2026-12-05）

> 目标：把「多个国产 agent 的免费额度」接进 YG，**不改 YG 源码**，只加配置 + 一个只读体检脚本。
> 硬边界：接的是**你自己的账号**；账号供给（批量注册、指纹轮换、账号买卖）不在本手册范围，
> 那属于账号风险问题，不是网关工程问题。

## 0. 今天的实测起点（2026-12-05）

| 项 | 实测 |
|---|---|
| `D:\yg-gateway\config.json` | `providers` 0 条，`fallback` 未启用 |
| 7863 生产实例 | 在跑 |
| 候选本地端口（8326/8325/18900/18899/8080/8000/3000/4141/11434/9000） | **0/10 有服务** |
| `check-channels.ps1` 自检 | 假端点两条路径实测通过：`/v1/models` 200 → `alive` + 打印模型名（退出 0）；全不通 → `unknown`（退出 1） |
| 结论 | D1 是空接线，第一步不是改配置，是先把渠道网关跑起来 |

体检命令（只读、不花配额）：

```powershell
powershell -NoProfile -File scripts\check-channels.ps1
powershell -NoProfile -File scripts\check-channels.ps1 -FromYgConfig   # D1 接线后复查
```

## 1. 十渠道清单（来源：OFM README 原文，非推断）

| 渠道 | 生态 | 凭证形态 | 备注 |
|---|---|---|---|
| LobsterAI | 有道 | 账号登录 | — |
| Qoder / Qoder 中国版 | 阿里系 | 账号登录 | 国内/国际两套域名 |
| TRAE | 字节 | 账号登录 | — |
| Cline | Cline | 注册 | 免费池，无需绑卡 |
| Loomy | 讯飞 | 账号登录 | — |
| Raccoon | 商汤 | 账号登录 | — |
| MiniMax Code | MiniMax | 账号登录 | — |
| ZCode | 智谱 | 账号登录 | — |
| Gemini (Code Assist) | Google | OAuth | 需要能访问 Google 端点 |
| OpenCode | OpenCode | 免密/会话 id | **默认停用**（见 §4） |

关键事实：OFM 把十个渠道**统一暴露在一个本地 OpenAI 兼容网关**上（默认 `127.0.0.1:8326`，Chat Completions + Responses），
插件自身的本地转发在 `18899/18900`（被占用会自动顺延并在设置页标注实际端口）。

> 也就是说：**你只需要接 1 个端口，不是 10 个。** 十渠道的轮换在它内部完成，YG 只认 `127.0.0.1:8326` 这一个上游。

## 2. 两种接线法（选一个，别混用）

### 2.1 `providers[]`：模型级路由（推荐，能参与选号与 auto）

```json
{
  "providers": [
    {
      "id": "ofm",
      "kind": "openai_compat",
      "quota": "window",
      "base_url": "http://127.0.0.1:8326/v1",
      "api_key": "<OFM 本地转发 Key>",
      "models": ["<从 /v1/models 抄回来的真实模型名>"],
      "enabled": true
    }
  ]
}
```

**必须同时建一个账号**：`auths/workbuddy-ofm-1.json`（**文件名必须以 `workbuddy` 开头**，`auth.go:485` 的 glob 是 `workbuddy*.json`，叫 `ofm-1.json` 会**根本不被加载**，而且不报错）：

```json
{ "uid": "ofm-1", "nickname": "OFM", "provider": "ofm", "api_key": "" }
```

原因（代码事实，`handler_provider.go:43-53`）：非 codebuddy provider 的请求先走**账号池选号**，
只在该 provider 的账号里选；没有账号 = 没有号可选，请求直接 503。`api_key` 留空则回落到
`providers[].api_key`（单 key 简化形态），填了就按账号级 key 计（多号各自独立计费）。
`uid` 是池内主键，多建几个就必须各不相同。

`models` 必须写真实名：`/v1/models` 返回什么就抄什么，别写 `auto`——`auto` 是 YG 自己的哨兵，
不是上游模型名。

### 2.2 `fallback.endpoints`：只在主池全挂时兜底（最省事）

```json
{
  "fallback": {
    "enabled": true,
    "endpoints": [
      { "base_url": "http://127.0.0.1:8326", "api_key": "<key>", "models": ["<真实模型名>"], "timeout_seconds": 120 }
    ]
  }
}
```

选择判据：**想让这些额度参与日常选号 → 2.1；只想在 CodeBuddy 池挂了时保命 → 2.2。**
2.2 的降级对客户端可见（`X-YG-Route: fallback`、`X-YG-Degraded: 1`），2.1 不可见。

## 3. 判定矩阵（接上以后必须按这个看，否则会把"上游抖"误判成"模型死"）

| 上游表现 | 判什么 | 动作 |
|---|---|---|
| `Model is unavailable` / 404 `model_not_found` | 模型被判死 | 从 `models[]` 摘掉，记一条 |
| 429（带 `Retry-After`） | 额度窗 | 按窗口冷却，窗口内本地拒绝，**不再向墙上送** |
| 429（无 `Retry-After`） | 额度窗 | 默认 6h（OFM 的实测默认值），可配 |
| 5xx / 超时 / 断网 | 上游抖 | **保持可达**，不进冷却，别摘模型 |
| 401 / 403 | 凭证失效 | 该账号冷却，等重新授权；不是模型问题 |
| 地区拦截 | 区域策略 | 单列 `region-limited`，不计入可用性 |

## 4. 明确不做（写死在手册里，防止漂移）

| 不做 | 理由 |
|---|---|
| `traceparent` / `b3` / 通配 `accept` 对齐官方客户端 | R8 保护面；抄了等于把风控引到你所有号 |
| 把十渠道的逆向逻辑写进 YG | 进程边界外挂；崩了不拖垮养号主链路；也不背维护债 |
| OpenCode 免密池走通用 provider | 它要求每请求铸造会话 id + 官方 UA + 工具声明，通用 transport 承载不了；要么用 OFM 原生车道，要么不接 |
| 批量注册 / 指纹轮换 / 账号买卖 | 账号供给问题，不是网关问题 |

## 5. D1 验收（可判定）

1. `check-channels.ps1 -Ports 8326` → `alive`，打印出模型样例 3 条。
2. 把样例里的真实模型名填进 `providers[].models`，重启 7863。
3. `GET /v1/models` 出现该模型；`GET /status` 里出现 `provider=ofm` 的账号。
4. 打一发 `POST /v1/chat/completions`（`max_tokens: 16`）→ 200 且 `content` 非空。
5. 停掉 OFM 网关 → 再打一发 → 返回 `upstream_error` 而不是 500 堆栈；`/status` 该 provider 不可用。
6. 恢复 OFM → 重新可用（不需要重启 YG）。

## 6. 与后续功能的关系

- **F15**（判定矩阵 + 免费道冷却）：本手册 §3 是它的需求来源，落地后这一节变成代码行为。
- **F17**（`FreeSpec` 补 rpm/rpd/tpd）：OFM 内部的日限额对你不可见，所以 D1 阶段只能靠 429 被动学习；F17 之后才能事前拦住。
- **F8**（provider 熔断）：§5 第 5 步现在只能"报错"，F8 之后变成"自动冷却 + 到期试探"。
- **F13**（`auth_kind=oauth_file`）：只有当你不想装 OFM、想直接读各渠道本地凭证时才需要；D1 不需要。
