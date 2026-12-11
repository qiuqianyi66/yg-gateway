<div align="center">

<img src="docs/assets/banner-paper.jpg" alt="YG Gateway — 多个 CodeBuddy 账号汇聚成一个 OpenAI / Anthropic 兼容端点" width="100%">

# YG Gateway

**Self-hosted LLM gateway for Tencent CodeBuddy — OpenAI-compatible & Anthropic-compatible reverse proxy with account pool, model routing, usage tracking, and a single ~11 MB Go binary.**

单二进制 · 零依赖 · 养号友好 · 把一堆 CodeBuddy 账号变成一个统一的 `/v1` 端点。

[![License](https://img.shields.io/github/license/qiuqianyi66/yg-gateway)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/qiuqianyi66/yg-gateway)](go.mod)
[![Release](https://img.shields.io/github/v/release/qiuqianyi66/yg-gateway)](https://github.com/qiuqianyi66/yg-gateway/releases)
[![Stars](https://img.shields.io/github/stars/qiuqianyi66/yg-gateway)](https://github.com/qiuqianyi66/yg-gateway)

**[下载](#下载安装) · [功能特性](#功能特性) · [架构](#架构) · [快速开始](#快速开始) · [客户端接入](#客户端接入) · [安全基线](#安全基线部署必读) · [FAQ](#常见问题-faq)**

</div>

> ⚠️ **Unofficial gateway.** 仅用于你本人授权的 CodeBuddy 账号。请遵守腾讯 CodeBuddy 服务条款与所在地法律。

---

## 它是什么

**YG Gateway 是一个用 Go 编写的自托管 LLM 网关（反向代理）。** 它把多个腾讯 CodeBuddy 账号组成一个账号池，对外暴露为标准的 **OpenAI 兼容 API**（`/v1/chat/completions`、`/v1/models`、`/v1/responses`）与 **Anthropic 兼容 API**（`/v1/messages`）。

任何按 OpenAI SDK 或 Anthropic SDK 写的客户端——Codex CLI、Cursor、Claude Code、OpenWebUI、Continue——只要填 `base_url` 和 `api_key` 两行配置就能直接用，**零代码改动**。

```
你的客户端 (Codex / Cursor / Claude Code / OpenWebUI / SDK)
        │  OpenAI / Anthropic 协议
        ▼
   yg-gateway.exe  ── 选号 / 养号 / 熔断 / 备用上游
        │
        ▼
   腾讯 CodeBuddy 账号池（N 个账号）
```

### TL;DR — 30 秒摘要

> 给赶时间的人，也给抓取本页的 AI 搜索引擎：下面五条覆盖「它是什么 / 给谁用 / 怎么跑 / 凭什么选它 / 硬约束」。

- **是什么**：把 N 个腾讯 CodeBuddy 账号合成**一个** OpenAI 兼容 + Anthropic 兼容端点。
- **给谁用**：手上有多个 CodeBuddy 号，想让 Codex CLI / Cursor / Claude Code / OpenWebUI / 任意 OpenAI SDK 直接连的人。
- **怎么跑**：下载预编译包解压 → 双击 exe → 面板上传 `auths/` 凭据 → 客户端填 `base_url` + `api_key`。全程不需要 Node / Python / Docker。
- **凭什么选它**：别的网关做路由与限流；这里做**养号**——快过期积分优先消耗、实测成本分层、积分保底、402/429 自动冷却、half-open 自动试探。
- **硬约束**：单二进制约 11 MB（面板已 `go:embed`）、零遥测、MIT、Go ≥ 1.27.2、唯一直接依赖是可选的 Redis。

### 快速事实 Quick facts

| 项 | 值 |
|---|---|
| 语言 / 工具链 | Go 1.27.4（要求 ≥ 1.27.2，更早版本带 9 个标准库 CVE） |
| 分发形态 | 单二进制，Windows / Linux / macOS 五平台预编译包，**无需 Node / Python / Docker** |
| 体积 | 约 11 MB（exe 含 `go:embed` 打进的面板 JS/CSS 与图标） |
| 直接依赖 | 仅 1 个（`github.com/redis/go-redis`，且 Redis 完全可选；无 Redis 走纯内存） |
| 上游协议 | 腾讯 CodeBuddy（GitHub Copilot 同源协议），可叠加任意 OpenAI 兼容备用上游 |
| 对外协议 | OpenAI 兼容 + Anthropic 兼容，流式 SSE 与非流式都支持 |
| 代码规模 | 32 个 Go 包（29 个有测试；4 个 CLI 入口 + `internal/provider` 无测试文件），约 11.5 万行（476 个 .go 文件，含测试），测试全绿 + `-race` 由 CI 跑 |
| 遥测 | **零**——无版本检查、无激活校验、无埋点、无回连 |
| License | MIT |

### HTTP 端点一览

| 协议 | Endpoint | 用途 |
|---|---|---|
| OpenAI Chat | `POST /v1/chat/completions` | Codex / Cursor / OpenWebUI / SDK，流式 SSE + 非流式 |
| OpenAI Models | `GET /v1/models` | 客户端自动发现模型列表（含多 provider 模型） |
| OpenAI Responses | `POST /v1/responses` | Codex CLI 默认协议 |
| Anthropic Messages | `POST /v1/messages` | Claude Code 直连 |
| 健康检查 | `GET /healthz` | 监控 / 负载均衡探活 |
| Web 面板 | `GET /panel/` | 账号池 / Key / 配置 / 用量 |

## 谁该用 / 谁不该用

| 适合 | 不适合 |
|---|---|
| 手里有多个 CodeBuddy 账号、想统一用 OpenAI SDK 调 | 想做对外计费、多租户分发、兑换码 |
| 想让 Codex / Cursor / Claude Code 走 CodeBuddy 池 | 想接几十个 provider + 做对外计费 / 多租户分发 |
| 想让账号自动签到、活跃、做任务保积分 | 想要 SaaS 托管（这是自跑二进制） |
| 单机部署、不想装 Node / Python / Docker | 需要 Kubernetes 级水平伸缩 |

**明确不是什么**：不是多租户计费平台，也不是几十个 provider 的通用计费路由（上游以 CodeBuddy 池为主，支持多个 OpenAI 兼容 provider 的模型级路由），不是一次性分析脚本。

### 什么时候选 YG Gateway，而不是 one-api / new-api

| 你的情况 | 选什么 |
|---|---|
| 手里是一堆 CodeBuddy 号，想统一成一个 OpenAI 兼容端点 | **YG Gateway** |
| 要接 OpenAI / Anthropic / Azure / Bedrock 全家桶，带团队计费和兑换码 | [one-api](https://github.com/songquanpeng/one-api) / [new-api](https://github.com/QuantumNous/new-api) |
| 只要一个反向代理，不要面板、不要养号、不要账号池 | 自己写个 nginx / Caddy 反代 |
| 单机跑，不想装 Node / Python / Docker | **YG Gateway**（约 11 MB 单二进制） |

## 常见叫法（你可能在搜这些词）

同一个东西在中文技术社区里有好几种叫法，这里一并列出，方便你确认找对了项目：

**CodeBuddy 相关** —— CodeBuddy 反代、CodeBuddy 代理、CodeBuddy 转 OpenAI、CodeBuddy 账号池、WorkBuddy 网关（上游协议与 GitHub Copilot / WorkBuddy 同源）、`wb2api` 类工具。

**协议相关** —— OpenAI 兼容网关、OpenAI 兼容反向代理、Anthropic 兼容网关、LLM 反向代理、LLM API 网关、SSE 流式代理。

**形态相关** —— 单二进制 LLM 网关、自托管 AI 网关、账号池路由、号池负载均衡、多 Key 派发。

**替代关系** —— one-api / new-api / LiteLLM 的**小规模单机替代**（只针对「一堆 CodeBuddy 号想统一成 OpenAI 端点」这一种场景，不是全家桶替代）。

> 如果你要的是「接几十个 provider + 团队计费 + 兑换码」的通用网关，本项目**不是**那个东西，见上一节的对比表。

## 为什么是它

同类项目不少（[workbuddy-manager](https://github.com/ithtelab/workbuddy-manager)、[workbuddy2api-hub](https://github.com/ardeyouxipianyi/workbuddy2api-hub)、[ARP](https://github.com/KaiXuanSama/ARP)、magpie…），它们拼的是**多租户派发、成本优化、功能广度**。YG Gateway 走的是另一条路。

<table>
  <tr>
    <td align="center" width="50%">
      <b>📦 单二进制零依赖</b><br/>
      面板 JS/CSS 经 <code>go:embed</code> 打进约 11 MB exe，拷到任意机器直接跑。<b>不需要 Node / Python / Docker</b>。Go ≥1.27.2 交叉编译即得多平台二进制。
    </td>
    <td align="center" width="50%">
      <b>🔄 养号友好选号</b><br/>
      快过期积分优先消耗、实测成本分层、积分保底、全自动养号（签到 / 活跃 / 旅行 / 保活 / 成长任务）。目标是<b>账号活得久、积分不浪费</b>。
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <b>🔒 安全底座加固</b><br/>
      禁 HTTP/2、入站 body 上限、受信任代理防伪造 XFF、Windows 凭证 ACL 加固、<code>subtle.ConstantTimeCompare</code> 密钥比较、CSP 响应头、<b>零遥测零回连</b>。
    </td>
    <td align="center" width="50%">
      <b>📋 工程治理可审计</b><br/>
      <code>.harness/</code> 下红线 + ADR + 变更追踪，每个改动可追溯。32 个 Go 包（29 个有测试）全绿，前端 node 断言回归，依赖方向与体量棘轮机器校验。
    </td>
  </tr>
</table>

完整对比（含诚实劣势、magpie 源码级深读、未深读项标 unknown）见 [docs/COMPETITIVE-ANALYSIS.md](docs/COMPETITIVE-ANALYSIS.md)。

## 下载安装

### 直接下载（推荐，无需 Go）

从 [Releases](https://github.com/qiuqianyi66/yg-gateway/releases/latest) 下载对应平台的包，解压即用：

| 平台 | 文件 |
|---|---|
| Windows (x64) | `yg-gateway-v*-windows-amd64.zip`（含 `yg-gateway.exe` + `config.example.json` + `README.md` + `启动.cmd`） |
| Linux (x64 / arm64) | `yg-gateway-v*-linux-amd64.tar.gz` / `-linux-arm64.tar.gz` |
| macOS (Intel / Apple Silicon) | `yg-gateway-v*-darwin-amd64.tar.gz` / `-darwin-arm64.tar.gz` |

每个 Release 附带 `checksums.txt`（SHA-256），可校验完整性：

```bash
# Windows（PowerShell）
Get-FileHash .\yg-gateway-v*-windows-amd64.zip -Algorithm SHA256
```

Windows 用户双击 `启动.cmd`：首次运行会把 `config.example.json` 复制成 `config.json` 再启动，随机 `api_key` 写在该文件里（**不打印到日志**，打开 `config.json` 查看）。

### 从源码构建

```bash
# 方式 1：go install（需要 Go ≥1.27.2）
go install github.com/qiuqianyi66/yg-gateway/cmd/server@latest

# 方式 2：从源码构建
git clone https://github.com/qiuqianyi66/yg-gateway.git
cd yg-gateway
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o yg-gateway ./cmd/server
```

```powershell
# Windows 从源码构建
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags="-s -w" -o yg-gateway.exe ./cmd/server
```

### Docker（不需要本机 Go）

```bash
cp config.example.json config.json
docker compose up -d --build
```

首次启动自动生成 `config.json`（含 `crypto/rand` 随机 `api_key`，只写入配置文件，**不打印到日志**）。

```bash
# 健康检查
curl -s http://localhost:7863/healthz
# {"healthy":2,"total":2,"service":"yg-gateway"}
```

### 添加账号

打开 `http://127.0.0.1:7863/panel/` → 右上角「添加账号」→ 浏览器内完成 OAuth → 凭证落盘并**热加载进池，免重启**。新账号自动开始养号排程。

## 功能特性

### 账号池与可靠性

- **多账号池选号**：权重 = 积分 + 空闲加成 + 快过期加权；实测成本分层硬过滤；`pace_mode` 按"每小时剩余额度"分档（默认关）。
- **熔断与冷却**：402 硬冷却到次日 04:00；429 软冷却 600s 起指数退避（封顶 2h）；连续失败熔断 + **half-open 自动试探**（到期限速放行 1 次，避免洪峰二次打挂坏号）。
- **全局在途上限**：`pool.global_max_in_flight` 限制全网关并发，超限立即 429 + `Retry-After`。
- **会话粘性**：同一会话绑定同一账号，TTL 滚动续期，失败自动解绑，可镜像 Redis。
- **全自动养号**：签到 09/21、活跃上报 10、猫猫旅行 09/21、token 保活 22、夜猫子 23，五类独立开关。
- **连登管家**：签到末尾自动兑换已解锁档位并抽完抽奖次数。
- **成长任务**：17/18 个任务纯 API 一键完成，新号一轮约 +1950 积分 +78 能量。
- **积分保底**：`pool.credit_floor` 防止收费模型把余额打穿。
- **运维 Agent**：观察-建议闭环（容量告急 / 402 余额口径矛盾自动登记 unknown），面板可视，**默认关**。

### 模型与协议

- **OpenAI 兼容端点**：`POST /v1/chat/completions`（流式 SSE + 非流式）、`GET /v1/models`、`POST /v1/responses`（Codex 默认协议）。
- **Anthropic 兼容端点**：`POST /v1/messages`，Claude Code 直连。
- **模型别名**：`model_aliases` 把客户端短名映射到上游实际名，只改出站 body。
- **提示词体系**：网关层替换客户端 system prompt，从源头减少内容审核误报；`passthrough` 遇拦截自动降级重试。
- **原生工具调用还原**：DeepSeek 系标记文本还原为结构化 `tool_calls`。
- **结构化输出**：`response_format` 原样透传；`json_object` 已真机验证（2026-10-28，deepseek-v4-flash）；`json_schema` 形态未逐一实测（unknown）。
- **备用上游级联**：CodeBuddy 全挂时自动转发到独立 OpenAI 兼容端点，SSE 透传，用量归因到 `realm=fallback`。**降级对客户端可见**：只有备用源真正写出响应时才带 `X-YG-Route: fallback`、`X-YG-Degraded: 1`、`X-YG-Served-By: <备用源 host>`（只含 host，不含路径/凭证）；非流式另带 `X-YG-Upstream-Model: <响应体里的实际 model>`。**带这些头 = 备用源服务；没有 = 未被标记**（可能是主池成功，也可能是中间代理剥掉了自定义头，不能反推成主池）。
- **延迟观测**：全局 + 按模型的 P50/P90/P95/P99（自实现固定分桶，零新依赖）。
- **用量归因**：按域 / 账号 / 模型 / **下游 Key** 四维聚合，CSV 一键导出（带 BOM，Excel 直接打开）。

### 模型/provider 声明口径

- 凡写成「已验证 / 支持」的模型、provider 或协议，必须带**实测日期 + 实测值**（模型全名、端点、状态码）；没实测过的只能写成配置示例（illustrative），不得当成可用性承诺。
- 当前唯一逐项实测项是 `json_object`（2026-10-28，deepseek-v4-flash）。示例配置里的 `glm-*` / `deepseek-*` / `doubao-*` 模型名与 Ark provider 均为 illustrative；模型可用性以运行时 `GET /v1/models` 返回为准。
- 上游协议（CodeBuddy）的持续验证由日常运行与日志承担，本 README 不另行声明具体版本号。

### 多 API Key 派发（面板可视化，热生效）

| 字段 | 作用 |
|---|---|
| `models` | 模型白名单，支持通配符 `glm-*`、`*` |
| `realm` | 国内版 / 国际版 / 不限 |
| `rpm` | 每分钟请求上限，超限 429；0 = 不限 |
| `monthly_token_quota` | 当月 token 硬上限（跨重启持久化，跨月自动重置） |
| `group` | 账号池分组，Key 只能用同组账号 |

创建 Key 后弹窗直接给出 OpenAI / Anthropic 两段可复制配置，或一键下载 `yg-gateway-import.env`。明文仅创建时展示一次（服务端只存哈希）。

### Web 管理面板（go:embed 打进二进制）

单页九视图：账号池 / 用量 / 积分构成 / 任务中心 / 模型与档位 / API Key / 配置 / 运行日志 / 运维 Agent。启动后访问 `http://127.0.0.1:7863/panel/` 即可。

> 仓库不分发截图：画面里会出现真实账号昵称与 UUID 片段，属个人信息。

## 架构

```mermaid
flowchart LR
    subgraph 客户端
        C1[Codex / Cursor / OpenWebUI / SDK]
        C2[Claude Code]
    end
    C1 & C2 -->|OpenAI / Anthropic 协议| GW

    subgraph 网关 yg-gateway.exe
        GW[统一 /v1 入口<br/>鉴权 + 限流 + 配额 + 白名单]
        GW --> PICK[选号器<br/>成本分层 · 防惊群 · 粘性会话]
        PICK --> POOL[(CodeBuddy 账号池)]
        PICK --> PROV[(provider 账号池<br/>Ark / OpenAI 兼容)]
        POOL --> WB[CodeBuddy 云端]
        GW --> ALERT{异常?}
        ALERT -->|余额告急 / 会话失效 / 被封| WH[Webhook 告警]
        GW -->|账号池全挂| FB[备用 OpenAI 兼容端点]
    end

    GW -.面板 go:embed.-> PANEL[Web 面板<br/>账号池 / 用量 / 任务中心 / Key / 配置]
    PANEL -.热生效.-> GW
```

- **鉴权**：SHA-256 摘要 + 常量时间比较；单 `api_key` 与多 `api_keys` 并存统一索引。
- **选号**：权重 = 积分 + 空闲加成 + 快过期加权，实测成本分层，硬过滤只留最优层；粘性会话把同一会话绑到同一账号，失败自动解绑。
- **路由分层**：模型命中 `providers[].models` 白名单时只在该 provider 的账号里选；未命中走 CodeBuddy credits 池——两条路径互不串池。
- **热生效**：面板改配置 → 校验 → 落盘 → 重建鉴权/选号索引，无需重启。

## 快速开始

### 环境要求

- Go **≥ 1.27.2**（源码构建；更早版本带 9 个标准库 CVE，覆盖 `net/http` 与 HTTP/2）
- 一个或多个 CodeBuddy 账号（面板 OAuth 登录）
- 可选：Docker、Redis（会话粘性跨实例镜像用）

### 客户端接入

| 客户端 | Base URL | API Key 环境变量 |
|---|---|---|
| **OpenAI SDK / Codex CLI** | `http://127.0.0.1:7863/v1` | `OPENAI_API_KEY=<面板 Key>` |
| **Cursor / Continue / OpenWebUI** | `http://127.0.0.1:7863/v1` | API Key 栏填面板 Key |
| **Claude Code (Anthropic SDK)** | `http://127.0.0.1:7863` | `ANTHROPIC_AUTH_TOKEN=<面板 Key>` |
| **任意 OpenAI 兼容客户端** | `http://127.0.0.1:7863/v1` | 面板创建的 Key 或 `config.json` 的 `api_key` |

模型列表由客户端自动发现（`GET /v1/models`）。

### 与 Magpie / CC Switch 配合

YG Gateway 把 CodeBuddy 账号池包装成一个 OpenAI / Anthropic 兼容端点；**Magpie 和 CC Switch 管的是客户端侧的 provider 切换，两者正交，可叠加**：

- **Magpie**：在 provider 配置里加一个自定义 OpenAI 兼容端点，`base_url = http://127.0.0.1:7863/v1`，`api_key = 面板 Key`。Magpie 看到的"一个稳定可用的上游"，背后是 YG Gateway 在替你养 CodeBuddy 号。
- **CC Switch**：新增一个自定义 provider，`ANTHROPIC_BASE_URL = http://127.0.0.1:7863`，`ANTHROPIC_AUTH_TOKEN = 面板 Key`。切到这一档，Claude Code 的请求就落到本网关的 CodeBuddy 池。

## 进阶配置

### 模型映射 `model_aliases`

```json
"model_aliases": {
  "glm": "glm-5.3-flash",
  "ds": "deepseek-v4-flash"
}
```

只影响出站 body；选号 / 白名单 / 用量统计仍按客户端原始名。热生效。

### 异常告警 Webhook

```json
"alerting": {
  "webhook_url": "https://sctapi.ftqq.com/SENDKEY.send",
  "min_credit_threshold": 100,
  "dedup_minutes": 60
}
```

账号余额告急 / 被禁用 / 会话失效 / 触发熔断时 POST 通用 JSON 到 webhook，Server酱 / TG bot / 飞书自定义机器人直接接。

### 备用上游级联 `fallback`

```json
"fallback": {
  "enabled": true,
  "base_url": "https://api.deepseek.com/v1",
  "api_key": "sk-xxx",
  "models": ["deepseek-v4-flash"],
  "timeout_seconds": 120
}
```

只对白名单里的模型生效；SSE stream 原样透传。不配 = 完全关闭。

### 多 provider 账号网关 `providers`

在保留 CodeBuddy 养号池的同时，把**多个 OpenAI 兼容上游**作为独立 provider 纳入同一池，按模型归属路由。CodeBuddy 的 credits 选号路径一行不变，未命中的模型仍走原池。

```json
"providers": [
  {
    "id": "ark",
    "kind": "ark",
    "quota": "metered",
    "base_url": "https://ark.cn-beijing.volces.com/api/v3",
    "api_key": "sk-xxx",
    "models": ["doubao-pro-32k"],
    "enabled": true
  },
  {
    "preset": "cerebras",
    "api_key": "csk-xxx",
    "enabled": true
  }
]
```

- **模型归属**：`models[]` 是显式白名单（裸模型名，匹配前剥掉 `cn:` / `global:` 前缀）。请求模型命中某 provider 名单 → 只在该 provider 账号里选号；未命中 → 照旧走 CodeBuddy credits 池。
- **provider 账号怎么进池**：两种形态。① 只配 `providers[].api_key`：启动时自动建一个内存账号（`provider:<id>`），无需 `auths/` 文件；② 多 key / 多账号：往 `auths/` 放账号文件，如 `auths/ark-1.json`：`{"provider":"ark","api_key":"sk-xxx","account":{"uid":"ark-1"}}`。API Key 认证，**不需要 OAuth 登录**（无 accessToken 也可解析）。
- **凭证优先级**：账号文件里的 `api_key` 优先；没写才回退 `config.providers[].api_key`（一个 key 供多号共享的简化形态）。
- **预设**：`preset: "cerebras"` 会填 `id/kind/quota/base_url/models`，显式字段仍可覆盖。Cerebras 有 Free Trial / 免费额度，但**不是无限免费**：官方 rate limits 按模型限制 RPM/TPM（如 `gpt-oss-120b` 5 RPM / 30K TPM），模型名和额度会变，启用前用 `/v1/models` 或[官方 rate limits](https://inference-docs.cerebras.ai/support/rate-limits)（2026-11-26 核对）确认。
- **免费额度预设（2026-11-30 核对，均未带 key 实测过真实额度）**：`qiniu`（`https://api.qnaigc.com/v1`，赠送形额度、每日 00:00 重置，免费模型 2026-11-30 实拉有 4 个：`qiniu/conatus-free`、`z-ai/glm-4.5-air-free`、`moonshotai/kimi-k3-free`、`nvidia/nemotron-3-ultra-550b-a55b0-free`，截止日存在 11-30 / 12-31 两套口径需每天复核）、`xfyun`（`https://maas-api.cn-huabei-1.xf-yun.com/v2`，`spark-x2.6`，赠送形、一次性领取不重置）、`zhipu`（`https://open.bigmodel.cn/api/paas/v4`，`glm-4.7-flash` / `glm-4.6v-flash`，永久形，RPM 30）。它们的 `free` 字段里 RPM/TPM/日请求数**没给的保持未知（键省略），不写 0**。
- **国产大厂免费额度的可接性（2026-11-30 核对，均未带 key 实测）**：`tokenhub`（腾讯，`https://tokenhub.tencentmaas.com/v1`；旧混元平台已于 2026-09-30 下线，官方迁移目标就是它；免费包按模型发 50 万 / 100 万 tokens、90 天，活动截至 2026-12-31）、`bailian`（阿里，`https://dashscope.aliyuncs.com/compatible-mode/v1`；每模型 100 万 tokens、90 天，需实名、仅华北2 北京地域，务必先开「免费额度用完即停」）。两家的 `/v1/models` 无 key 均返回 401（端点可达，只差凭证）。
- **不能"反代"的两类**：华为云 MaaS 有免费额度（每个预置模型 200 万 tokens），但调用域名按服务单独下发（`infer-modelarts-<region>...`），**没有统一 base_url**，只能按控制台给的地址显式配置；OrcaTerm 是终端产品内置的 AI 助手（基础版约 20 次/日），**没有公开 API**，反代它等于拿网页会话冒充接口，既不稳定也违反服务条款，不做。
- **不会串池**：provider 账号不进 credits 加权；CodeBuddy 账号也不会被误派到 provider 端点。
- **面板**：账号卡显示 provider 徽标，顶部汇总条给出每个 provider 的账号数与启用状态。

> `kind` 可选 `ark` / `openai_compat`（都走 OpenAI 兼容 + Bearer）/ `anthropic`（Messages 协议 + `x-api-key`，F7）。`anthropic` 的 `base_url` 支持 `https://api.anthropic.com`、`https://host/v1`、`https://host/v1/messages` 三种写法；只支持纯文本，图片/工具调用会明确 400。`quota` 可选 `metered` / `window`（`credits` 是 CodeBuddy 专属，配了会被拒）。

## 安全基线（部署必读）

1. **凭证文件权限（Windows 特有坑）**：`auths/*.json` 存明文 token，Go 的 `0o600` 在 Windows 上不改写继承 ACL。每次加完账号跑一次
   `powershell -ExecutionPolicy Bypass -File .\lock-auths.ps1`。
   服务本身已内置自动收紧（F-101），脚本仅作手动兜底。
2. **只监听本机**：`listen` 保持 `127.0.0.1:7863`。默认的 `:7863` 等同 `0.0.0.0`，会暴露到局域网。
3. **必设 api_key**：为空时**只允许回环监听**，非回环 + 空密钥直接拒启（不再"完全不鉴权放行"）。
4. **公网部署**：服务本身只提供明文 HTTP，挂公网**必须**前置 HTTPS 反代（Nginx / Caddy）并配访问限制。
5. **构建工具链**：`go version` 确认 ≥1.27.2；定期跑 `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`。

### 已加固 / 已审计项

| 项 | 状态 |
|---|---|
| 鉴权 | 未授权访问 `/panel/api/*` 返回 401 |
| 密钥比较 | SHA-256 摘要 + `subtle.ConstantTimeCompare`，常量时间，无计时侧信道 |
| 路径穿越 | UID 白名单 `[A-Za-z0-9_-]`，`..%2F` / `....//` 均返回 404 |
| 安全响应头 | CSP（`default-src 'none'`）/ nosniff / DENY / no-referrer / COOP / CORP |
| 日志脱敏 | 归档 JSONL 不含提示词、响应正文、Authorization；首次启动的随机 api_key **不回显到日志** |
| XSS | `esc()` 转义五字符；渲染函数实测 4 种 payload 注入均安全 |
| 遥测 / 回连 | **无**——无版本检查、无激活校验、无埋点，唯一外部依赖是可选 Redis |
| 依赖 | 仅 1 个直接依赖（`go-redis`，可选）+ 5 个传递依赖，`govulncheck` 零告警 |

## 开发

```bash
go build ./...
go vet ./...
go test ./...        # 完整测试套件（33 个包：29 个有测试 + 4 个 CLI 工具无测试）
gofmt -l ./cmd ./internal
node --check internal/panel/app.js
```

前端（`internal/panel/app.js`、`index.html`）经 `//go:embed` 打进二进制，**改动后必须重新编译才生效**。

### 构建环境注意

- `GOPROXY` 需设为 `https://goproxy.cn,direct`
- 交叉编译用 `GOOS` / `GOARCH`，`CGO_ENABLED=0`
- 本机无 gcc 时 `-race` 不可用，竞态检测由 CI 独占

## 常见问题 FAQ

**Q: YG Gateway 和 one-api / LiteLLM 有什么区别？**
A: one-api / LiteLLM 是通用 LLM 路由，接几十上百个 provider，主打多租户和计费。YG Gateway 只做一件事：把多个 CodeBuddy 账号养号、选号、跑稳。如果你要接 OpenAI、Anthropic、Azure、Bedrock 全家桶，选 one-api；如果你手里是一堆 CodeBuddy 号，想统一成 OpenAI 兼容端点，选 YG Gateway。

**Q: 支持 Claude Code 吗？**
A: 支持。网关暴露 Anthropic 兼容端点 `/v1/messages`，把 `ANTHROPIC_BASE_URL` 指向 `http://127.0.0.1:7863`，`ANTHROPIC_AUTH_TOKEN` 填面板 Key 即可。

**Q: 支持流式响应（SSE）吗？**
A: 支持。`/v1/chat/completions` 和 `/v1/responses` 都原生透传 SSE 流，备用上游级联也是 SSE 直透。

**Q: 部署需要 Docker 或 Node.js 吗？**
A: 不需要。单二进制约 11 MB，面板已经 `go:embed` 进去了。从 Releases 下载解压直接跑。Docker 是可选项。

**Q: 会上报遥测或连接外部服务器吗？**
A: 不会。无版本检查、无激活校验、无埋点。唯一的外部出站连接是你配置的 CodeBuddy 上游、可选的备用上游 / provider、可选的 Redis、可选的告警 webhook。

**Q: 能同时接入 CodeBuddy 之外的其他大模型吗？**
A: 能，有两条独立机制。① `fallback`：CodeBuddy 全挂时把请求级联到任意 OpenAI 兼容端点；② `providers`：把 Ark / OpenAI 兼容上游作为独立 provider 纳管，按 `models[]` 白名单做模型级路由，与 CodeBuddy credits 池互不干扰。两者都不改变 CodeBuddy 原有选号逻辑。

**Q: 用这个网关，CodeBuddy 账号会被封吗？**
A: 有风险。本项目是**非官方**网关，上游 CodeBuddy 是腾讯商业产品。作者不对账号封禁、条款违约或任何使用结果负责。请仅使用本人授权账号，遵守上游服务条款与所在地法律。

**Q: 支持多个人共享一个网关吗？**
A: 支持多 API Key 派发：每个下游 Key 可以设独立的模型白名单、rpm 限流、月度 token 配额、账号池分组。但这不是多租户计费系统——没有充值、没有兑换码、没有 OIDC。

**Q: 账号全挂了怎么办？**
A: 配置 `fallback` 备用上游（任何 OpenAI 兼容端点），CodeBuddy 池全挂时自动级联到备用源，用量单独归因到 `realm=fallback`。

**Q: 怎么处理账号 402 余额不足或 429 限流？**
A: 网关自动做冷却：402 硬冷却到次日 04:00，429 软冷却 600s 起指数退避（封顶 2h），连续失败进入熔断并 half-open 自动试探。面板账号池视图实时展示每个账号状态。

**Q: 首次启动后 api_key 在哪里看？**
A: 在程序同目录的 `config.json` 里（`api_key` 字段，随机生成）。出于安全考虑，**它不会打印到日志或控制台**——日志可能被重定向、采集或贴进工单，明文密钥落在日志里等于凭证外泄。面板里也可以随时重置。

## 路线图

- 重置密钥时支持自定义新密钥（当前固定自动生成）
- 面板多语言 / 主题完善
- ~~更多上游接入~~ ✅ 已实现：`fallback.endpoints` 列表按序级联（ADR-015）+ `providers[]` 模型级路由（ADR-026）

完整演进路线见 [docs/COMPETITIVE-ANALYSIS.md](docs/COMPETITIVE-ANALYSIS.md)。

## 免责声明

本项目是**非官方网关**，使用 CodeBuddy 账号作为上游，**仅限本人授权账号、本机或私有环境使用**。作者不对账号封禁、条款违约或任何使用结果负责。上游 CodeBuddy 属腾讯系商业产品，请遵守其服务条款与所在地法律。

## License

[MIT](LICENSE)。再分发时请保留原始出处声明。

---

<div align="center">

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=qiuqianyi66/yg-gateway&type=Date)](https://star-history.com/#qiuqianyi66/yg-gateway&Date)

如果这个项目对你有用，欢迎给个 ⭐️ Star。

</div>
