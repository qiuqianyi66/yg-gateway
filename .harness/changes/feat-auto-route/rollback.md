# feat-auto-route — 回滚

## 一行回滚

```powershell
cd C:\Users\yanha\Desktop\yg-gateway
Remove-Item internal\server\autoroute.go, internal\server\autoroute_test.go -Force
```

然后把 `internal/server/chatflow.go` 里 `resolveModel` 之后的 `if bareModel == AutoModel { ... }` 整块（约 8 行）删掉。

## 验证回滚干净

```powershell
go build ./...                       # 必须 exit 0
go test ./internal/server -count=1   # 必须 PASS
gofmt -l ./cmd ./internal            # 必须无输出
```

## 影响面

纯新增路径：只有显式传 `model=auto` / `cn:auto` 才会进入，其它模型名走原逻辑不受影响。回滚不需要改配置、不需要迁移数据、不需要重启之外的动作。
