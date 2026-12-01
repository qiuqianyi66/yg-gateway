# fix-utf8-content-decode（响应体解码：`.Content` 会把 `×` 读成 `Ã—`；补第三条门禁）

日期：2026-12-01　状态：已修 + 门禁已加 + A/B 实测对比

## 证据（同一份响应，两种读法，天壤之别）

`GET /v1/models`（20 个模型 id，其中 18 个带成本后缀 `×0.xx`）：

| 读法 | 含 `×` 的 id | 含 `Ã` 的 id |
|---|---|---|
| `[Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray())` | **18** | 0 |
| `[string]$r.Content`（PS 5.1 缺 charset 时按 Latin1） | **0** | **18** |

也就是说老写法下**每一个带成本后缀的模型 id 都是坏的**（`cn:glm-5.2 ×0.79` → `cn:glm-5.2 Ã0.79`），
而 `check-free-lanes.ps1` 恰恰要靠这些 id 做匹配和记账。

## 改了什么

1. `scripts/check-free-lanes.ps1` 的 `Get-Http`：
   - 请求体改 `[Text.Encoding]::UTF8.GetBytes($body)` + `ContentType 'application/json; charset=utf-8'`；
   - 响应体改 `RawContentStream + UTF8`（错误分支的 `StreamReader` 也显式传 `[Text.Encoding]::UTF8`）。
2. `scripts/pre-commit.ps1` 检查 3 加**第三条判据**：整个文件既不用 `RawContentStream` 也不用
   `StreamReader`、却直接读 `.Content` → 报错。按文件豁免，避免误报：
   全仓只有 `deploy-prod.ps1` 命中"有 `.Content` 且无 `RawContentStream`"，而它用的是
   `StreamReader`（默认 UTF8）→ 豁免，扫下来 0 违规。

## 怎么验证

牙齿（临时造一个只读 `.Content` 的文件）：

```
[FAIL] PS UTF-8 契约: _tmp-content-probe.ps1:2  直接读 .Content（缺 charset 时按 Latin1 解码）→ 用 RawContentStream + UTF8 或 StreamReader(…, UTF8)
提交前检查未通过（1 项）   exit=1
```

删掉后复跑：`[OK] 处理 PowerShell 脚本无 UTF-8 契约违规（扫 18 个 .ps1）`，exit 0。
`check-free-lanes.ps1` 本身仍正常（当前 config 没有 provider preset → 按设计 `exit 2` 并给出加键示例）。

## 附带发现（不改，属站侧的包）

我用 `Invoke-WebRequest ... .Content` 拉 `/status` 时，`model_costs[].provenance.basis` 的中文全是乱码
（`å­ 3 æ¬¡å®æµ…`）。根因同一条：服务端 JSON 响应没带 `charset=utf-8`。绝大多数客户端
（浏览器 / Python requests / Go）按 RFC 8259 默认 UTF-8 解析，不受影响；**PS 5.1 会中招**。
若要彻底消除，可在 `internal/server` 的 JSON 响应加 `; charset=utf-8` —— 那是站侧的包，我只记录不动。

## 未覆盖

- 门禁是按文件的启发式：文件里只要出现过 `RawContentStream`/`StreamReader` 就不再报，
  理论上同一文件其它位置仍可能用 `.Content` 读响应（当前无此情况）。