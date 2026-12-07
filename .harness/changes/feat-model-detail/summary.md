# feat-model-detail — F6 GET /v1/models/{id}

- 日期：2026-12-07
- 类型：协议面补齐（只读端点）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` §F6

## 改了什么

1. `internal/server/models_handler.go` — `modelByID`：返回与 `/v1/models` 同口径的单条
   模型对象；匹配顺序 ① 与列表 id 逐字相等（含 `cn:` 前缀与 ` ×0.05` 倍率后缀）
   ② 归一化裸名相等（去前缀/后缀）。都没有 → 404 `model_not_found`。
2. `internal/server/handler.go` — 注册 `GET /v1/models/{id}`（与列表同鉴权 + 只读限流）。
3. `internal/server/modelbyid_test.go` — 契约用例 + 归一化表。

## 为什么

OpenAI 兼容客户端（Cursor / Cline / SDK）会拿列表 id 回查详情；没有该端点时部分客户端
直接报"模型不存在"，与"列表里有"自相矛盾。

## 怎么验证

| 验证 | 命令 | 结果 |
|---|---|---|
| 契约用例 | `go test ./internal/server -run 'TestModelByIDEndpoint\|TestNormalizeModelLookupID'` | ok |
| 精确 id / 裸名 / 404 | 同上 | 200 / 200 / 404+code |
| 全量门禁 | `scripts/pre-commit.ps1` | 通过 |

## 明确没做

- 未返回 provider 级 `supported_efforts` 等扩展字段（沿用列表的"缺失=未知"口径）。
- 未做 `/v1/models/{id}` 的模型级缓存（每次复用列表缓存，10min TTL）。

## 怎么回滚

`git revert` 本提交；纯新增路由，无配置/数据迁移。
