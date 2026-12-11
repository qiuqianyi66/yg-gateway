# autotask-realm-guard 变更记录

> 目录：`.harness/changes/autotask-realm-guard/`
> 类型：fix（账号安全门控），无数据库/配置迁移。

## 一、背景

growth 队列（`taskcenter.go`）早已对 `IsGlobal` / `IsEnterprise` 账号直接跳过，
但单账号手动入口 `accountTaskAuto` / `accountTaskAutoAll` 没有同口径门控。
这两个入口会执行 CN 成长/桌面剧本（含 `ReportDesktopEvent` 的 CN 域指纹），
若被直接调用到 global 账号，可能把 CN 形态请求发到 `workbuddy.ai`，属于
11140 风控面。正常 UI 不会给 global 展示待办，但 API 入口不应依赖 UI。

## 二、改了什么

`internal/panel/autotask.go`：

- `accountTaskAuto`：取到账号后先判 realm；
  global → 400 `global realm（无 CN 成长任务体系）`；
  enterprise → 400 `enterprise realm（无 CN 成长任务体系）`；
  在解析 `task_code`、加账号锁、任何上游调用之前返回。
- `accountTaskAutoAll`：同样门控，避免一键全量绕过单任务入口。

不改动：growth 队列既有门控、CN 账号行为、桌面指纹/UA 字符串（R8 红线）。

## 三、验证

- 新增 `TestPanelAutoTaskAccountTaskAutoRejectsGlobal`、
  `TestPanelAutoTaskAccountTaskAutoAllRejectsGlobal`：
  400 + 错误文本含 `global realm` + 上游调用 0 次。
- `go test ./internal/panel -count=1` 通过（40s，全包）。
- `gofmt -l` 无输出。

## 四、回滚

`git revert <commit>` 即可；无状态/配置变更，无需重启以外的操作。
