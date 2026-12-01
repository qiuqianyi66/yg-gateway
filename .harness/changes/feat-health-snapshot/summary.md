# feat-health-snapshot（每日一行健康快照：把「当天人数/余额/临期/流量」攒成趋势）

日期：2026-12-01　状态：已实现，两次运行验证「首行建表头 + 后续追加」

## 为什么

`/status` 与 `/metrics` 给的都只是**当下**。而 M1 要判的东西（当日消耗 vs 当日发放、池子健康度趋势、
容量余量）本质是**跨天**的。今天一天里「余额 / 临期 / 健康号数」这三样我手工算过五六次，
每次口径还不完全一样 —— 不落盘就只能反复重算，而且看​不出趋势。

## 新增 `scripts/snapshot-health.ps1`

一行一条快照，追加到 `artifacts/health/daily.csv`（该目录已被 `.gitignore` 忽略，属本地趋势数据，不入库）：

```
ts, healthy, total, paused, disabled_field, cooling, credits_sum, credits_expiring,
hours_to_earliest, requests_total, tokens_prompt, tokens_completion, tool_calls, free_lanes
```

- 数据源：`/status`（账号与积分）+ `/metrics`（求和 requests/tokens/tool_calls）+ 可选跑一次
  `check-free-models.ps1` 取免费车道数（`-SkipLanes` 可跳过）。
- 拿不到的字段写 `unknown`，**不写 0**；服务或配置读不到就 `exit 2` 且**不写空行**。
- 只读：不写生产目录、不打印 key。

首次实测（2026-12-01 21:37）：

```
healthy=1/4 paused=3 disabled=3 余额=10109 临期=3193 最早到期=12-03 13:07（39.5h） 免费车道=2
requests_total=1686  tokens_prompt=7,334,635,511  tokens_completion=22,915,334  tool_calls=359
```

## 顺带查清一个字段语义（会误导人的那种）

`/status` 顶层 `disabled` **不是**「账号 disabled 标志为 true 的数量」：

| 观测 | 值 |
|---|---|
| 顶层 `disabled` | **3** |
| 账号里 `disabled == true` 的个数 | **0** |
| 账号里 `paused == true` 的个数 | **3** |

即**顶层 `disabled` 把 paused 也算进去了**（聚合口径 = 不可调度数）。所以：
`healthy + disabled` 会重复计数，`disabled` 与 `paused` **不能相加**。
CSV 里该列因此命名为 `disabled_field`（原样取顶层），并在输出里写明这条注记。

## 怎么验证

1. 删掉 CSV 后跑一次 → 生成表头 + 1 行；再跑一次 → 变 3 行（表头 + 2 行），确认是**追加**不是覆盖。
2. 数值与手工核对一致（余额 10,109 / 临期 3,193 / 39.5h / 免费车道 2）。

## 未覆盖 / 待定

- **跨天趋势本身还没被验证**（今天只有同一天的两行）——真正的价值要等几天数据。
- 没有自动定时：要不要挂成每日任务（例如每天 09:00）由你决定，我没擅自建。
- `tokens_prompt` 是累计值（重启会归零），跨天差值要自己注意重启点。