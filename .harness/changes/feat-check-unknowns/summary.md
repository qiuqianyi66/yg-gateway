# feat-check-unknowns（把 unknown 台账摊开，而不只是一个 gauge 数字）

日期：2026-12-01　状态：三条路径实测（默认 / -FailOnOpen / 服务不可达），门禁 11/11 通过

## 为什么

`/metrics` 只暴露 `yg_gateway_unknowns_open 3` —— 一个数字看不出「不知道什么、需要什么
才能知道」。而 AGENTS.md 把 unknown 当**一等公民**：登记必须带 `requires`、带 `revision`，
消解只能由合格的观察证据完成。真正的内容在 `/panel/api/opsagent/status` 的
`unknowns_open[]`（今天实测 3 条，全是「某号某模型成本 tier 未定」）。以前每次都要手敲
一坨命令去读，还容易把「读不到」误写成「0 个」。

## 新增 `scripts/check-unknowns.ps1`

- 只读 `opsagent/status`，逐条打印 `id / question / requires / revision`。
- 检查纪律：**每条 unknown 都必须带 requires + revision**，缺了就点名「台账不合格」。
- 拿不到端点、或端点换了形状（没有 `unknowns_open` 字段）→ `exit 2` 并写 **unknown，
  绝不写成「0 个」**（四态纪律：missing coverage is unknown, not absence）。
- 与 `/metrics` 的 `yg_gateway_unknowns_open` **对账**：两处计数不一致就 WARN（可观测性漂移）。
- 默认即使有 open unknown 也 `exit 0`：按项目纪律 **unknown 是信号不是故障**；
  需要把它当门禁时用 `-FailOnOpen`（有则 `exit 1`）。

## 怎么验证（2026-12-01 22:00 实测）

| 命令 | 结果 |
|---|---|
| `powershell -NoProfile -File scripts/check-unknowns.ps1` | 列出 3 条（hy3 / nonexistent-model-xyz / hy4-preview-f 的成本 tier 未定），`[OK] 3/3 条都带 requires + revision`，`[OK] gauge=3 与清单一致`，**exit 0** |
| 同上 `-FailOnOpen` | 同样 3 条 + WARN，**exit 1** |
| `-Base http://127.0.0.1:7999` | `opsagent/status 读不到：…（unknown，不当作 0 个）`，**exit 2** |
| `powershell -NoProfile -File scripts/pre-commit.ps1 -Fast` | 检查 1–11 全通过，**exit 0** |

## 顺带查清的字段语义

`/status` 顶层 `disabled=3` 是**聚合的「不可调度数」**，含 paused（账号里 `disabled==true`
实际是 0）。这个坑已在 `feat-health-snapshot` 记录；本脚本不读该字段，避免重复计数。

## 回滚

删掉脚本即可：无依赖、不改配置、不改任何既有端点。

## 未覆盖

- 不消解 unknown：本脚本只读。按纪律，消解需要「一次上游返回 `usage.credit` 的真实调用」
  （每条的 `requires` 已写明），且**推断不能消解推断**。
- 不检查 `unknownReg` 内部 revision 链完整性（那是服务端 registry 的职责，入站 API 看不到）。
- `check-unknowns.ps1` 不挂定时任务；是否每天跑由使用者决定。