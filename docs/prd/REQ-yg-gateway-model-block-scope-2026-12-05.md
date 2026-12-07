# REQ — 模型级阻塞判定带 realm/group 范围（修「域内全灭被报成全池 503」）

## 必要性

2026-12-05 生产实锤：cn 两号对 `deepseek-v4.1-flash` 同时吃 6004，global 域同模型
仍可用。`Pool.ModelBlocked` 按全池判定 → global 号「还能服务」→ 返回
`Blocked=false`，错误退化为 503 `no_healthy_account`。DSH 按可重试处理，17:11
连续重试 7 次并持续撞上游限流。错误语义与真实故障范围不一致，同时误导人和客户端
（前者以为号全挂了，后者无退避重试加剧 6004）。

## 背景

- 选号已经 realm/group 感知：`PickExcludingForRealmGroupClass(..., realm, group, ...)`。
- 阻塞判定 `Pool.ModelBlocked(model)` 无范围参数（`chatrun.go` 调用点）。
- 后果：`chatflow.go` 的 `model_unavailable` 分支（400 + 换模型建议 + 最早解封）
  只要别的域有号就永远进不去。

## 需求（Given-When-Then）

Given realm=cn 的 key，cn 域所有可选号都对该模型冷却、global 域同模型可用
When 选号失败
Then 返回 400 `model_unavailable`，hint 带被挡号数与最早解封时刻，**不再** 503

Given realm=global 或不限域
When 选号失败
Then 行为与旧版逐位一致（零回归）

Given key 绑定 group
Then 阻塞判定只在 group 内统计（与选号 `realmOK` 同一谓词）

Given 判定范围内没有可选账号（真没号 / 范围写错）
Then 仍返回 `no_healthy_account`，不冒充模型问题

## 非目标

- 不改选号逻辑、不改冷却时长与 6004 分类。
- 不改 `model_unavailable` 的状态码（维持 400）。
- 不做跨域自动切换或模型自动降级。

## 验收（测试可证伪）

- `TestModelBlockedRealmScoped`：cn 全灭 → Blocked；global 有号 → 不阻塞；不限域 → 不阻塞。
- `TestModelBlockedGroupScoped`：组内全灭 → Blocked；组外有号 → 不阻塞。
- 原 10 个 `ModelBlocked` 用例补 `, "", ""` 后全绿。
- 生产：部署后 cn key 请求全冷却模型 → 400 `model_unavailable`（非 503）。
