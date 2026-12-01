# fix-ps51-utf8-and-credit-ledger（PS 5.1 三个 UTF-8 坑 + 请求级记账 + 更正一条错结论）

日期：2026-12-01　状态：已修并实测（免费车道 2 条、中文往返正常、记账与 reqlog 一致）

## 1. 为什么（本轮是从一个错结论查出来的）

上一批（`fix-regression-default-model`）我写了一条结论：

> `cn:hy4flash-free ×0` 是 200 + `finish_reason=length` + `content=""`（空回答），
> 不能当健康基线，可作 P0-2 空回答检测的复现样本。

**这条是错的。** 复测（`max_tokens=512`）时它 `finish=stop`、content 正常、`credit=null`（免费不计费）
—— 它是**可用的零积分车道**。当时看到 `length + content=""`，是我自己把 `max_tokens` 设成 16
造成的：推理模型把 16 token 全用在 thinking 上，正文自然是空。**预算不足 ≠ 空回答缺陷。**

顺着这条错误结论追下去，发现三个会**同时污染结论与账本**的 PowerShell 5.1 陷阱。

## 2. 三个 UTF-8 坑（都在脚本里，都会静默出错）

| # | 坑 | 症状（实测） | 修法 |
|---|---|---|---|
| A | 请求体传字符串 | PS 5.1 按 ANSI 编码 body → 中文 prompt 与 `×` 变成 `?`；reqlog 里留下 `cn:glm-5.2 ?0.79` | `-Body ([Text.Encoding]::UTF8.GetBytes($body))` + `charset=utf-8` |
| B | 响应体解码 | 响应缺 charset 时按 ISO-8859-1 解码 → `×` 变 `Ã—`（码点 195,151 vs 正常 215）、中文回答乱码 | `[Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray())` |
| C | 读 reqlog | `Get-Content` 默认按 ANSI 解码 UTF-8 日志；且网关持有写句柄，`ReadAllLines` 直接抛 *being used by another process* | `FileStream('Open','Read','ReadWrite')` 共享读 + 显式 UTF8 StreamReader |

后果：B 让 `×` 与 reqlog 永不相等 → 记账匹配失败；A 让发出去的模型名被破坏 → 记账对象都对不上；
C 让「读日志」这条兜底路径也失效。三者叠加的表现就是**每一格积分都显示 0**。

## 3. 记账口径：别用 `/status` 差值

`/status` 的 `credits` 是**拉取快照**。一轮 20 次探测 reqlog 记了约 1.4 credits，`/status`
前后差却是 0（30s 后才变成 10300）。所以「扣不扣积分」只能读**请求级**账本 reqlog 的
`credit` 字段：`null` = 免费不计费；数值 = 实际扣除；取不到 = **unknown（不写 0）**。

## 4. 改了什么

- **新增 `scripts/check-free-models.ps1`**：筛 `×0` 或未标倍率的模型，各发一发（默认
  `max_tokens=512`），按请求级账本报「可用 · 免费不计费 / 可用 · 扣积分 N / 空回答 / 不可用」。
  - `-Filter "glm-5.2,wb-lite"` 定向复测（按 `×` 之前的 ASCII 段匹配，避开命令行编码问题）。
  - 自动候选模式下**熔断**：一旦发现某候选真扣积分就停测后面的（防止未标倍率的模型跑成账单）。
- **修 `scripts/measure-m0.ps1`**：请求体/响应体都改 UTF-8 —— 否则中文任务在报告里全变乱码，
  M0 结论不可信（已用中文 prompt 往返验证：答 `积分池是系统预设的、可灵活调配…` 正常落盘）。
- **修 `scripts/check-free-lanes.ps1`** 同源的 `Get-Http` 编码问题（同一模式）。
- **更正** `fix-regression-default-model/summary.md` 与 `docs/HANDOFF-2026-12-01.md §9` 里
  「hy4flash-free 是空回答」的错误归因（保留原文 + 追加更正，不抹掉审计痕迹）。

## 5. 怎么验证

- `check-free-models.ps1`（默认，2026-12-01 16:25）：

  | 候选 | HTTP | finish | content | credit | 判读 |
  |---|---|---|---|---|---|
  | `cn:hy4flash-free ×0` | 200 | stop | 正常 | **null** | 可用 · 免费不计费 |
  | `cn:wb-lite` | 200 | stop | 正常 | **null** | 可用 · 免费不计费 |
  | `cn:hy4-preview-f` | 400 | - | - | - | 不可用 |

  结论行：`可用零积分车道 2 条`，退出码 0。
- 定向复测 `-Filter "glm-5.2,…"` → `Δ=0.01 → 可用 · 但扣积分 0.01`（修前一律显示 0）。
- `measure-m0.ps1` 中文往返：prompt/answer 中文均正常，免费模型 `Δ 0`。
- **`max_tokens` 是判据的一部分**：16 → 13~14 个模型 `length + content=""`（假空回答）；
  512 → 全部 `stop` + 非空。所以「空回答」这类结论**必须标注 max_tokens**，否则不可复现。

## 6. 回滚

删 `check-free-models.ps1`；两个脚本的编码改回 `-Body $body` 会退回「中文乱码 + 记账恒 0」
（不建议）。无配置项、无 wire 变更。

## 7. 未覆盖

- 免费车道名单会变：本脚本是「此刻」的快照，不是承诺；每次回归前重跑一次即可。
- `-Filter` 匹配基于 `×` 前的 ASCII 段，模型若改成别的命名风格会匹配不到（报错退出，不静默）。
## 追加（2026-12-01 16:40）：M0 测量器改用请求级账本

同一个根因在 `scripts/measure-m0.ps1` 上也存在：它原来用 `/status` 的前后差算消耗，而那
**是快照、会滞后**（实测一轮 1.4 credits 的消耗，前后差是 0）。M0 报告里那一列因此不可信。

- 新增 `Get-ReqCredit`（FileStream 共享读 + 显式 UTF8 + 请求前起点 + 15s 窗口），
  按任务读 reqlog 的 `credit`：`null` → 免费不计费；数值 → 实扣；取不到 → unknown（不写 0）。
- 报告改为：`积分（请求级）` 为**主账**，`/status 快照差` 保留但标注「仅参考」；
  总消耗 = 请求级求和，unknown 单独计数并写明「未计入」。
- 顺带修 `tasks.json` / `config.json` 的读取编码（`-Encoding UTF8`）——否则任务标题与
  模型名里的 `×`/中文会变乱码，`model` 直接打错。

验证（2026-12-01 16:40，两条自测任务，非 M0）：

```
[F1] cn:wb-lite                  → 积分（请求级）：免费不计费   /status 快照Δ：0（滞后）
[P1] cn:deepseek-v4.1-flash ×0.11 → 积分（请求级）：0.01        /status 快照Δ：0（滞后）
总消耗（请求级）0.01
```

即：快照差全是 0（如预期滞后），请求级给出真实 0.01 —— 这正是要修的「消耗恒为 0」。
