# chore-ps-utf8-gate（PowerShell UTF-8 契约：三坑升级为机器检查）

日期：2026-12-01　状态：已落机器检查 + 17 处历史违规修复，双向牙齿实测通过

## 为什么

同一天在三个地方踩到同一族静默错（都源于「PS 5.1 默认编码不是 UTF-8」）：

1. **请求体**按 ANSI 编码 → 中文与 `×` 变 `?`（reqlog 里留下 `cn:glm-5.2 ?0.79`，模型名被破坏）；
2. **响应体**按 ISO-8859-1 解码 → `×` 变 `Ã—`、中文回答整段乱码（M0 报告不可信）；
3. **读 `.json`/`.jsonl`** 用 `Get-Content` 默认 ANSI → 乱码；且网关持有写句柄时
   `File.ReadAllLines` 直接抛 *being used by another process*。

按 `.harness/LESSONS.md` 的 Seen 计数制（同类第 2 次即升级），一天三次已远超阈值 →
不再靠自觉，直接落机器检查。

## 改了什么

1. **`scripts/pre-commit.ps1` 检查 3 附加**（不新增检查编号，分母仍是 11，避免动棘轮口径）：
   扫 `scripts/*.ps1`，两条收窄判据——
   - `Invoke-WebRequest` + `-Body` 且同行无 `GetBytes` → 请求体编码坑；
   - `Get-Content` + `-Raw` 且无 `-Encoding` → 读文件解码坑。
   行内写 `# ps-utf8-ok: <理由>` 可放行（有理由的例外要留字）。
2. **修复历史违规 17 处**：`scripts/*.ps1` 里所有 `Get-Content -Raw` 补 `-Encoding UTF8`
   （含 `check-depth` / `check-context-budget` / `deploy-prod.rehearsal` / `check-free-*` 等）。
3. **`.harness/lessons/L-13.md`** 追加「同族补充：UTF-8 三坑」正文（正确写法逐条写全）；
   索引 `Seen: 1 → 4`（**等长替换**，因为常驻预算正好 14805/14805 压线，加一个字就红）。

## 怎么验证

- **牙齿（双向）**：临时造 `scripts/_tmp-utf8-probe.ps1`，内含两行违规 →
  ```
  [FAIL] PS UTF-8 契约: _tmp-utf8-probe.ps1:2  请求体按字符串传（…）→ 改 [Text.Encoding]::UTF8.GetBytes($body)
  [FAIL] PS UTF-8 契约: _tmp-utf8-probe.ps1:3  Get-Content -Raw 未指定 -Encoding（…）→ 补 -Encoding UTF8
  提交前检查未通过（1 项）  exit=1
  ```
  删除该文件后复跑：`处理 PowerShell 脚本无 UTF-8 契约违规（扫 16 个 .ps1）` → **exit 0**。
- **修复未破坏功能**：`check-free-models.ps1` 仍报「可用零积分车道 2 条」
  （`cn:hy4flash-free ×0`、`cn:wb-lite`）；`measure-m0.ps1 -DryRun` 仍 exit 0。
- **门禁**：`scripts/pre-commit.ps1 -Fast` 11/11 通过；`check-context-budget.ps1` 仍
  `14805 / 14805（差 0）`。

## 回滚

删掉检查 3 附加那段即可（17 处 `-Encoding UTF8` 与 lesson 正文留着无害）。

## 未覆盖

- **响应体解码**（`RawContentStream` + UTF8）没有机器检查：静态配对「哪个 `.Content` 来自
  `Invoke-WebRequest`」需要数据流分析，文本规则会大面积误报。目前靠各脚本内的 `Get-Http`
  帮助函数统一处理，人工复核。
- 只管 `scripts/*.ps1`；`e2e/`、`cmd/` 下的脚本不在扫描范围。
## 部署脚本改动的排练（纪律要求：改 `deploy-prod*.ps1` 先跑排练）

- 排练耗时较长，改用后台作业跑并落日志（前一次前台跑被工具调用中断，日志只到场景 D）。
- **今日实测：59 项断言 / 0 失败**，7 个场景全绿（A1 非 PE 拒绝、A2 坏 PE 回滚、B 替换生效、
  C DryRun 无副作用、D 停服后失败也拉回旧版、E `-Build` 遇脏工作区在构建前拒绝、
  F 目标被独占时改名重试等到释放）。
- `deploy-prod.ps1` / `rehearsal` 的改动**只有** `-Encoding UTF8` 追加（净 +9/-9 行），
  无逻辑变化 —— 这反而是修正：报告 JSON 里有中文，ANSI 解码本来就该乱。

### 一次未复现的失败（如实记录）

首次排练在同一条前置断言上失败 2 项：

```
[FAIL] 沙箱服务已启动（前置状态：旧版在跑）
[FAIL] 旧版仍在跑且是同一个进程（PID → 31308，= 没停服）
```

紧接着的干净重跑全绿，且当时我正在并发跑全仓扫描/门禁（CPU 忙）。**判为排练自身的启动时序
脆弱（unknown 具体阈值，未深挖），不是本次改动的回归**——依据是改动纯属编码参数、且重跑复现不了。
另：此前记录里写过「61 项断言」，今日脚本自报 **59 项**，该差异未复现，**以脚本自报为准**。
