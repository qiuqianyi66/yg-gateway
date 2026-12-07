# model-block-scope 变更记录

需求：docs/prd/REQ-yg-gateway-model-block-scope-2026-12-05.md

## 一、改了什么

- `internal/pool/cooldown.go`：`ModelBlocked(model)` → `ModelBlocked(model, realm, group)`；
  用 `guardsAt(now, realm, group).realmOK(e)` 过滤，与选号同一谓词；锁从 `Lock` 改 `RLock`（纯只读）。
  范围为空时保持原全池语义（零回归）。
- `internal/server/chatrun.go`：选号失败快照改为传 `bareModel, realm, group`（原只传 bareModel），
  `groupFilteredOut` 复用同一 group 变量。
- `internal/pool/modelblocked_test.go`：原 10 处调用补 `, "", ""`；新增
  `TestModelBlockedRealmScoped`（cn 全灭/global 有号/不限域三态）与
  `TestModelBlockedGroupScoped`。

## 二、怎么验证的

- `go test ./internal/pool ./internal/server`：全绿。
- 全量门禁：`scripts/pre-commit.ps1`（结果见交付说明）。
- 生产：部署后 cn key 请求被模型级冷却的模型，应返回 400 `model_unavailable` 而非 503。

## 三、怎么回滚

- 代码：`git revert` 本次提交；无状态迁移、无配置键新增。
- 生产：`scripts/deploy-prod.ps1` 每次换版留 `backup_path` 与 sha256；退出码 2 表示已自动回滚。

## 四、边界与未知

- 错误码 503→400 属契约变更：把 4xx 当不可恢复的客户端会直接报错而非重试——这是期望行为。
- 11102 场景与 6004 走同一判定路径，未单独实测 realm 差异（行为应一致）。

## 五、生产验证（2026-12-05 18:05）

- 部署：`scripts/deploy-prod.ps1 -Build -Feature model-block-scope`，退出码 0；健康 4/4，冒烟三条全过。
- 新 exe sha256 `05EA65E0976AECF1`；备份 `D:\yg-gateway\yg-gateway.exe.pre-model-block-scope-20261205.bak`（sha256 `C647BFF5B5EC8EE1`）。
- 实弹：cn key 请求 `cn:hy4-preview-f`（cn 两号被 11102 全锁、global 同模型有号）→
  **400 `model_unavailable`**，hint=`model_blocked: 2 account(s) cooling down this model;
  earliest unblock at 2026-12-05T23:37:36+08:00; upstream: 11102 model not available`。
  旧逻辑此处为 503 `no_healthy_account`。
- 构建来源：临时 worktree 的 `HEAD + 本次改动`（commit `97dbc92`）。工作区其余 70 条
  未提交改动未纳入，避免越界带上生产。
