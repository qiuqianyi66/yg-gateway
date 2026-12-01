# fix-deploy-move-retry（换版脚本：改名替换加等待重试）

日期：2026-12-01　状态：已修、排练 61/61、随 agent-p1 批次部署 7863

## 为什么（实测触发）

2026-12-01 用 `scripts/deploy-prod.ps1 -Build -Feature agent-p1` 换版，停在第 3/6 步：

```
[FAIL] 替换失败：Cannot create a file when that file already exists.
[OK]   已恢复旧版运行并通过健康检查（healthy=1/4）     → 退出码 1
```

这句话读起来像「路径写错了」，实际是**目标文件被独占打开、没给 FILE_SHARE_DELETE**。
受控实验（`$env:TEMP\swap-test`）复现：同目录下 `Move-Item -Force` 覆盖一个仍被
`FileShare.Read` 持有的文件，报的就是这句；锁放开后同样的调用成功。

根因不是「改名替换」这个方案错（方案本身对：覆盖要写权限，改名只要 delete 共享），
而是**改名这一步没有等待重试**——`Copy-WithRetry` 那一侧早有重试（排练 A1 实测过句柄
延迟），改名这一侧没有。旧实例刚被 taskkill / 残留 launcher 还没放句柄的窗口期正好落在这里。

## 改了什么

- `scripts/deploy-prod.ps1`：新增 `Move-WithRetry`（400ms 间隔、默认 20s 上限，逻辑与
  `Copy-WithRetry` 同形）；`Replace-Binary` 的改名步骤改走它。**判据不变**：超时仍然失败，
  返回原始错误文案，调用方照旧走回滚。注释里写明那句英文错误文案的真实含义，免得下一个人
  又照着字面去查路径。
- `scripts/deploy-prod.rehearsal.ps1`：新增**场景 F**——另一个进程独占目标 exe 3 秒后放开，
  断言换版仍然退出码 0、`stage=done`、没走回滚、新实例在跑。

## 怎么验证

- `powershell -NoProfile -File scripts/deploy-prod.rehearsal.ps1` → **61 项断言 0 失败**
  （原 55 项 + F 的 6 项）。
- 场景 D/F 互为对照，这就是**牙齿**：同一个锁机制下
  - D（锁一直不放）→ 替换失败、退出码 1、回滚把旧版拉回来；
  - F（3 秒后放）→ 等到释放、替换成功、退出码 0。
  删掉 `Move-WithRetry`，F 立刻退化成 D 的行为（退出码 1）→ 断言红。
- 生产实测：同一条 `-Build -Feature agent-p1` 命令复跑通过（见部署报告
  `D:\yg-gateway\data\logs\`）。

## 回滚

`scripts/` 两个文件回退即可，无配置项、无数据迁移、无 wire 变更。行为回到「改名一次不成即失败」。

## 未覆盖

- 没有把「等待上限」做成参数：20s 与 `Copy-WithRetry` 的默认一致，够覆盖进程退出的
  句柄释放窗口；真出现超过 20s 的占用（例如杀软长时间扫描），仍然失败并回滚，只是更慢。
- 只改了本仓的换版脚本；生产机上若有人手工 `Copy-Item` 覆盖 exe，这段保护不生效。
