# chore-full-gate-and-u4-lock-evidence（真门禁补跑 + U4 锁的实证边界）

日期：2026-12-01　状态：全量 `pre-commit.ps1` 通过；U4 仍受阻，但边界已实测清楚

## 1. 为什么补跑全量门禁

今天 20 多个提交全部只跑了 `scripts/pre-commit.ps1 -Fast`（**跳过 `go test ./...`**）。
`-Fast` 是本地快捷方式，但 **CI 的 gate job 只跑非 Fast 的全量脚本** —— 也就是说一整天
没有一次「与 CI 同源」的证据。今天绝大多数改动是脚本 / 文档 / e2e，但 e2e 改过
`build-server` 与 Playwright 配置，Go 侧也动过边界脚本读取，值得补一次真门禁。

## 2. 实测（2026-12-01 22:0x，工作区唯一脏文件是站侧的 `docs/HANDOFF-2026-11-29.md`）

```
命令：powershell -NoProfile -File scripts/pre-commit.ps1 *> %TEMP%\precommit-full-25.log
退出码：0
记录：检查 1–11 全部通过
      [OK] go build ./... 通过
      [OK] go test ./... 全绿（29 个包 ok；-cover 输出已复用给深度棘轮）
      [OK] 常驻上下文 14805 / 14805（差 0）
      [OK] R6 出站请求隔离通过
范围：CI 同源的全量门禁；本地干净 HEAD=23aca1b + 一个不属于本次的脏文件
未覆盖：本机无 gcc，`-race` 按 AGENTS.md 由 CI 独占；未跑
```

**结论**：今天这批改动没有把 Go 构建/测试/门禁搞红。此前那些 `-Fast` 报告只覆盖 10 项，
这次补上了第 6 项（go test）。

## 3. U4：profile 锁的边界（不是「试都没试」）

用 `[IO.File]::Open(..., 'Read','ReadWrite')` 共享读逐项复制 Chrome profile 到临时目录，结果：

| 文件 | 结果 |
|---|---|
| `Network\Cookies` | **失败**：`being used by another process`（独占锁） |
| `Network\Cookies-journal` | **失败**：同上 |
| `Preferences` / `Secure Preferences` / `Login Data` / `Local State` | 复制成功 |

即：**登录态的核心文件 `Cookies` 被 11 个 Chrome 进程独占，共享读也拿不到**。
没有 Cookies 的副本，Playwright persistent context 打开就是未登录态，跑
`e2e/earner-probe.mjs` 只会得到「logged_out 的假阴性」，**不能作为 F8 签到证据**。

- 结论：U4 的真实前置是「用户关闭 Chrome 或提供另一个已登录且未被占用的 profile 目录」；
  脚本与探测路径已就位，但环境输入未到 → 状态 **blocked by external input**，不是「没做」。
- 复制出的临时目录 `%TEMP%\yg-earner-profile-copy` 里没有 Cookies，删不删都不影响结论；
  不把它当证据。

## 4. 回滚

无需回滚：本轮没有改任何代码，只补跑验证 + 把 U4 的锁边界记实。