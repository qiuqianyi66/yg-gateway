# feat-channel-onboarding — D1 前期工作

- 日期：2026-12-05
- 类型：前期工作（文档 + 只读脚本，**零行为变更**，未触及任何 Go 代码）
- 关联：`docs/plans/2026-12-05-breadth-master-plan.md` D1

## 改了什么

1. `docs/runbooks/agent-channels.md` — 十渠道旁挂接入手册：接线两法（`providers[]` / `fallback.endpoints`）、
   配置模板、判定矩阵、明确不做清单、D1 六步验收。
2. `scripts/check-channels.ps1` — 本地渠道网关只读体检：TCP → `GET /v1/models`，
   四态输出（alive / need-auth / bad-path / unknown），不打印 key，不花一次生成。

## 怎么验证

| 路径 | 命令 | 结果 |
|---|---|---|
| 正常 | 假端点 18082 → `check-channels.ps1 -Ports 18082` | `alive 200 2`，打印 `chan-a, chan-b`，退出 0 |
| 读取配置 | 临时 config（base_url 指向 18083）→ `-FromYgConfig` | `alive 200 1`，打印 `ofm-model-x`，退出 0 |
| 全不通 | `check-channels.ps1 -TimeoutSec 1` | 10 条 `unknown`，退出 1 |
| 生产配置 | `-FromYgConfig` 读 `D:\yg-gateway\config.json` | `config 里没有任何指向本机的 provider/fallback`，退出 0 |

## 关键坑（写进手册了）

- `auths/` 的 glob 是 `workbuddy*.json`（`internal/auth/auth.go:485`）：账号文件叫 `ofm-1.json` **不会被加载，也不报错**。
- provider 光配 `providers[]` 不够，必须有一条对应账号，否则选号无号可选（`handler_provider.go:43-53`）。
- 本机对关闭端口的 TCP 表现是 **timeout 而非 refused**，"没起"和"被防火墙丢"分不出 → 一律记 `unknown`（符合四态纪律）。

## 怎么回滚

删两个新文件即可；未改配置、未动 `D:\yg-gateway`、未重启 7863。
