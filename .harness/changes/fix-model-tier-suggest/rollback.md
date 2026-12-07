# fix-model-tier-suggest 回滚方案

## 触发条件

- 全量测试转红且定位到本改动的两个文件
- 线上出现 hint 文案错乱（例如建议里出现被阻塞模型自己）
- 冒烟失败且确认与 hint 拼接有关（概率极低：只影响错误分支的字符串）

## 回滚步骤

纯源码，无二进制/数据变更：

```powershell
Set-Location C:\Users\yanha\Desktop\yg-gateway
git checkout -- internal/server/chatflow.go
Remove-Item internal/server/modeltier.go, internal/server/modeltier_test.go
```

若已构建并部署了二进制，按部署纪律回退：

```powershell
powershell -NoProfile -File scripts/deploy-prod.ps1 -Exe <上一版 yg-gateway.exe.vX.Y.Z>
```

## 回滚后必须验证

- `go test ./internal/server -count=1` 全绿
- `gofmt -l ./internal` 无输出
- `/healthz` 200、`/v1/models` 正常

## 已知风险 / 回滚不了的部份

无。本改动不写状态、不碰 `auths/`、不改 wire 形状；
唯一持久副作用是错误响应里多一段 hint 文本，回滚后即消失。
