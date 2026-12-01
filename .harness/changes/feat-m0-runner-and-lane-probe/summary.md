# feat-m0-runner-and-lane-probe（M0 测量器 + 免费通道探针）

日期：2026-12-01　状态：工具就绪并自测通过；U2/U3 的**人类输入**仍未到（任务清单 / key）

## 改了什么

1. **新增 `scripts/measure-m0.ps1`**（M0 十任务测量器）
   - 判据机器化：**完成 = 该任务的验收命令退出码 0**，不看模型自述「我改好了」；
     消耗 = `/status` 各账号 `credits` 求和的前后差值。
   - **拒绝编任务**：tasks.json 缺失 → exit 2；空数组 → exit 2；缺 `id/title/prompt/verify`
     任一项 → 整体拒绝 exit 2。这样「假任务凑数」在工具层就不可达。
   - 积分拿不到时写 `unknown`，不写 0（四态纪律）；上游失败逐条记 `error`，退出码 3 但不吞。
   - 判据只在 **10 条**时成立：条数不是 10 一律 `n/a` 并写明分母，避免「3 条 100%」被读成达标。
   - 产出：`artifacts/manual-tests/m0-<stamp>/report.md` + `results.json` + 每条模型输出 `.answer.md`
     （该目录已 gitignore）。

2. **修 `scripts/check-free-lanes.ps1` 的三处硬伤**（都会在「拿到 key 那天」当场卡死 U3）：
   - `-SkipHttpErrorCheck` 是 **PowerShell 7** 参数，本机只有 5.1（实测 5.1.26100）→ 真跑到
     4xx/5xx 会抛「找不到参数」而不是报状态码。改成 `Get-Http`（try/catch 取 Response），
     5.1/7 行为一致。
   - config 里只写 `{"preset":"zhipu","api_key":"..."}` 时**没有 base_url 字段**（preset 由 Go
     侧填充），旧版直接判 `skipped：没有 base_url` → 假跳过。现在显式 > preset 表回落。
   - 新增 `-Probe`：不读 config、不要 key，只验 preset 的 base_url 还活着；并顺带比对
     `internal/provider/provider.go` 的 `BaseURL`，不一致打 WARN（**以 Go 为准**，不让手抄表漂移）。

## 怎么验证

- `measure-m0.ps1` 自测（4 项守卫 + 1 次真跑，免费模型 0 积分）：
  缺文件 exit 2 / 空数组 exit 2 / 缺 verify exit 2 / `-DryRun` 形状校验 exit 0 /
  真跑 1 条 HTTP 200、验收退出码 0、`credits 10391 → 10391（Δ 0）`、report.md 生成。
- `check-free-lanes.ps1 -Probe`（2026-12-01 实跑，无 key）：

  | lane | HTTP | 判读 |
  |---|---|---|
  | qiniu | 200 | 92 个模型无需 key 即可列目录 |
  | xfyun | 401 | 端点活着，只缺凭证 |
  | zhipu | 401 | 端点活着，只缺凭证 |
  | tokenhub | 401 | 端点活着，只缺凭证 |
  | bailian | 401 | 端点活着，只缺凭证 |

  小结「可达 5 / 形态存疑 0 / 连不上 0」，**凭证未验 = UNKNOWN**。
- 七牛 4 个 free 模型 2026-12-01 复核：`qiniu/conatus-free`、`z-ai/glm-4.5-air-free`、
  `moonshotai/kimi-k3-free`、`nvidia/nemotron-3-ultra-550b-a55b0-free` **均仍在目录中**
  （观察，非承诺；92 个模型里 free 命名只有这 4 个）。

## 回滚

删 `scripts/measure-m0.ps1`；`check-free-lanes.ps1` 回退到旧版（会回到「有 key 就跑不通、
配 preset 就假跳过」的状态）。无配置项、无 wire 变更。

## 未覆盖

- 凭证仍缺：5 家的 `/models`+chat 实测必须等 key（U3 的验收项，`-Probe` 只能证端点）。
- `-Probe` 的 preset 表是 `provider.go` 的静态副本；漂移靠运行时 WARN 发现，不是编译期约束。
- M0 的十任务清单必须由用户给：本仓不编任务，工具在缺清单时直接拒绝。
## 追加：U4 探测脚本（`e2e/earner-probe.mjs`，2026-12-01）

- 只取证不硬闯：打开 `https://www.workbuddy.cn/profile/growth-center`（成长中心），存
  `before.png` + `dom-before.txt` + `probe.json`；登录态判读只输出
  `logged_in / logged_out / ambiguous / unknown`，**从不写「签到成功」**（成功要人看截图复核）。
- 默认**不点任何按钮**；要试签到必须显式 `--click-signin`，且只点文本完全匹配
  `签到 / 立即签到 / 领取 / 立即领取` 的可见按钮；点不到就记 `needs_human` 而不是猜选择器。
- 前置硬条件：Chrome 必须先退出——运行中的 Chrome 独占 `Default\Network\Cookies`
  （实测 `FileShare.ReadWrite` 也打不开），Playwright 无法复用登录态。
- 状态：脚本已就位但**未实跑**（2026-12-01 12:0x Chrome 仍在运行，profile 被占）。
  Chrome 退出后一条命令即可：`node e2e/earner-probe.mjs --profile "%LOCALAPPDATA%\Google\Chrome\User Data\Default"`。
