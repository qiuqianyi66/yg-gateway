# fix-e2e-pwsh-hardcode（面板冒烟在本机终于能跑起来）

日期：2026-12-01　状态：`npm test` 全绿（4 passed / 7.1s），面板第一次被浏览器级验证

## 问题：写死 `pwsh` → 面板冒烟在本机从未真正跑过

`e2e/playwright.config.ts` 的 `webServer.command` 与 `package.json` 的 `build:server` 都写死
`pwsh`。本机只有 Windows PowerShell **5.1**（`pwsh` 未找到），因此 webServer 起不来，
`npx playwright test` 一步就死在起服务上 —— 而部署脚本的冒烟只覆盖 API（`/v1/models` + 流式/非流式），
**面板 UI 没有任何覆盖**。也就是说 `go:embed` 进去的那套面板，今天之前没在本机被验证过。

## 改了什么

1. `e2e/playwright.config.ts`：按平台取解释器 —— `win32 → powershell`，其它 → `pwsh`，
   可用 `E2E_PSHELL` 覆盖。
2. 新增 `e2e/scripts/ps-run.mjs`（20 行）：跨平台调用 `.ps1`，`package.json` 的
   `build:server` 改走它，`test` / `test:headed` 因此同时可用。
3. 修一个连带坑：我第一次把命令写成 TS 模板字符串（反引号），被 PowerShell 当插值/转义吃掉，
   Playwright 报 `BABEL_PARSE_ERROR ... line 27`。改成字符串拼接 `PS_SHELL + ' ...'` 后正常。

## 怎么验证

```
cd e2e
npm test
→ Running 4 tests using 1 worker（chromium，串行）
  ok 1 密钥门：未登录自动弹出，错误密钥被拒不放行
  ok 2 正确密钥进入账号池并渲染统计条
  ok 3 八个视图全部可切换，标题/可见性/hash 正确，全程无 JS 报错
  ok 4 opsagent 视图存在且可加载（空池空态）
  4 passed (7.1s)   exit=0
```

测试实例是隔离的（`%TEMP%\yg-e2e`，端口 7864，`api_key=e2e-test-key`，零账号池 → 不触上游），
**与生产 7863 完全隔离**；`npm test` 会先重建 e2e 专用二进制再跑。

## 价值

- 面板的密钥门、登录、八视图切换、opsagent 视图现在有机器可跑的验收；spec 内断言 18 条，
  且**任一 pageerror / console.error 即失败**（"无 JS 报错"是八视图可用的硬条件）。
- 之前只能靠人眼看截图，现在一条命令。

## 未覆盖

- `test:headed`（有头模式）未跑：本机需要交互桌面，留给人用。
- **Linux CI 分支未实测**（`pwsh` 那条路径）：本机没有 pwsh → 该分支是 unknown，不是"已验证"。
- 7864 与部署排练沙箱共用端口：两件事不能同时跑（排练会报端口占用、排练会先清理残留）。