# M0 任务清单格式（`measure-m0.ps1 -Tasks <path>`）

> 这份文件只讲格式与要求，**刻意不放可直接运行的示例任务**：M0 的任务必须由你给，
> 任何「差不多能跑」的示例都会被当成真任务凑数，把 M0 变成假绿。
> 脚本自己也守这条——缺字段/空数组/文件不存在一律 exit 2。

## 一个任务长这样

```json
{
  "id": "T1",
  "title": "一句话说清要做什么",
  "prompt": "原样发给模型的完整指令（多行用 \n）",
  "verify": "powershell 命令；退出码 0 判完成",
  "model": "可选，缺省用 -Model 参数"
}
```

外面套一个数组：`[ {...}, {...}, ... ]`，**10 个**。

## 三条硬要求

1. **`verify` 必须是机器判据**，不是「看起来对」：
   - 好：`go test ./internal/pool/ -run TestCostTier -count=1`、`node --check web/panel/app.js`、
     `powershell -c "if ((Get-Content x.txt) -match '期望') {exit 0} else {exit 1}"`
   - 不好：`echo 完成`、`type 答案.txt`（永远 0）
2. **`prompt` 要自包含**：模型没有你的会话上下文，缺文件路径/函数名它会瞎猜。
3. **`id` 唯一**；顺序按你的优先级排（脚本按数组顺序跑，上游失败了也不会中断后面的）。

## 跑

```powershell
powershell -NoProfile -File scripts/measure-m0.ps1 -Tasks <你的 tasks.json>
powershell -NoProfile -File scripts/measure-m0.ps1 -Tasks <你的 tasks.json> -DryRun   # 只校验清单，不发请求
```

产出在 `artifacts/manual-tests/m0-<时间戳>/`：`report.md`（完成率/积分/逐条验收末 8 行）、
`results.json`、每条模型输的 `<id>.answer.md`。

## 口径提醒

- 完成 = **该任务 verify 退出码 0**；模型的自我评价不计分。
- 消耗 = `/status` 各账号 `credits` 求和的前后差；拿不到就写 `unknown`，不写 0。
- 判据（≥6/10 达标、5/10 补测、≤4/10 退回供给侧）**只在 10 条时成立**，条数不对报告写 `n/a`。
- 站侧那份 `docs/research/m0-result-2026-12-01.md` 是**单轮问答口径**（它自己打分 2/2），
  和本清单的「验收命令」口径不是一回事，不要合并成一个绿灯。
## 验收命令可用占位符（模型不能自己建文件，验收常要指向产物）

| 占位符 | 替换成 |
|---|---|
| `{out}` | 本次输出目录（`artifacts/manual-tests/m0-<时间戳>`） |
| `{id}` | 该任务 id |
| `{answer}` | 该任务的答案文件（`<out>/<id>.answer.md`） |

例（判据是内容级，不是 `exit 0`）：

```json
"verify": "$a = Get-Content \"{answer}\" -Raw; if ($a -match '1000000') { exit 0 } else { exit 1 }"
```

注意：只做字面替换，不转义 —— 路径含空格/中文时自己加引号。**别写 `cmd /c exit 0` 这类恒真命令**，
那等于没判据。
