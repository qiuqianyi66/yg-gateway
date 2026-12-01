# feat-free-spec-presets（F1 + F2 代码侧 + F7）

日期：2026-11-29　状态：代码与测试完成，**未提交、未部署**

## 改了什么

1. **F1 FreeSpec 数据结构**（`internal/provider/provider.go`）
   - 新增 `FreeForm`（A 一次性 / B 赠送重置 / C 永久 / D 纯试用）、`ResetKind`
     （unknown/none/daily/rolling_5h/weekly/monthly/one_shot）、`FreeLimits`
     （`RPM/TPM/DailyRequests` **全为 `*int`，nil = 未知**）、`FreeSpec`。
   - `Preset` 加 `Free *FreeSpec`；`Presets` 增 `qiniu` / `xfyun` / `zhipu` 三条；
     `LookupPreset` 把 `*FreeSpec` 一起深拷贝（浅拷贝会让调用方改到全局表）。
2. **F2 代码侧**：`internal/upstream/errors.go` 的 `Classify` 已满足 GWT-2
   （402；非 429 的 403/400 带 `hardMarkers` → `ErrHardCredit` → 长冷却到次日 04:00，
   不是永久禁用）。本次**未改分类逻辑**，只补 6 条测试把它钉死。
3. **F7 校准倍率暴露**（`internal/server/guardrail.go`）
   - `GuardrailStats` 加 `calibration_factor`（`*float64`，omitempty）与
     `calibration_need`（int，omitempty）。
   - `calibrationFactor()`：`median(upstream/est)`，样本 < `guardrailCalibrationMin`(10)
     返回 `(nil, 缺口)`；clamp [0.5, 2]；est/upstream ≤0 的样本跳过。
   - **刻意不作用于 gating**：est 是安全侧，自动缩放会让 413 边界随最近 20 条样本漂移。

## 为什么 F7 不是原计划那样

计划说「已攒 20 条样本、12 倍低估」。实测：生产 `/status` 的 `guardrail_stats`
是 `samples=0` / `est_vs_upstream=null`；`guardrail.go` 记录的 2026-11-27 340 条真机
样本 `min=0.99 / p10=1.02 / 中位 1.04 / p90 1.08`，**没有一条低估**。原前提不成立，
故降级为「只暴露、不自动改判定」。

## 怎么验证

- `internal/provider/provider_test.go`（新，4 条）：未知限速字段序列化后**键不存在**
  （不是 0）；已知 rpm=30 正常出现；改 LookupPreset 返回值不污染全局表；三家
  各覆盖一种额度形态且都有 `verified_at`。
- `internal/server/guardrail_factor_test.go`（新，3 条）：2 条样本 → nil + need=8；
  12 条 → 0.8；极端偏差 clamp 到 2；est=0 样本不参与；`Snapshot()` 样本不足时
  factor 为 nil、够 10 条时为 1.0。
- `internal/upstream/quota403_test.go`（新，3 条）：403/400 + 额度语义 → `ErrHardCredit`；
  不会被读成 `ErrSessionDead`/`ErrAccountFault`；空体/HTML 403 仍是 `ErrWafBlock`。
- 门禁：`go build ./...` 0；`go vet` 0；`go test ./... -count=1` 全绿；
  `gofmt` 无输出；`check-boundaries` 0；`check-depth` 未回退（metrics 84.6%→86.5%、
  server 83.9%→85.1%）；`check-harness` 0；`check-context-budget` 14805/14805 未超。

## 2026-11-30 追加（白嫖可用性）

- **qiniu 的 models 从 1 个扩到 4 个**：公开 `GET https://api.qnaigc.com/v1/models` 实拉
  92 个模型，其中 `-free` 结尾 4 个：`qiniu/conatus-free`、`z-ai/glm-4.5-air-free`、
  `moonshotai/kimi-k3-free`、`nvidia/nemotron-3-ultra-550b-a55b0-free`（observation，
  2026-11-30）。免费名单会变，别当长期契约。
- **zhipu 的 RPM=30 撤回**：官方价目页只写「免费」，没有给 RPM/TPM；原先那个 30 是
  拍出来的，按四态纪律改成未知（键省略），Notes 里记「社区实测约 1 req/s」但**不进契约**。
  官方口径另确认：GLM-4.7-Flash（200K）与 GLM-4.6V-Flash 输入/输出/缓存全免费，需实名，
  新用户另有 2000 万 tokens 赠额。
- **组装路径已实跑验证**：`config.providers[]` 只写 `{"preset":"qiniu|x|zhipu","api_key":...}`
  就够，`normalizeProviders` 会展开 id/kind/quota/base_url/models（`cmd/server`
  新增 `TestNormalizeProvidersFreePresets`，含重复 preset 的 id 冲突用例）。
- **新增 `scripts/check-free-lanes.ps1`**：读 config 里的三条通道，验 `/models`（可选 `-Chat`
  再打一次 chat/completions），无 key 报 skipped（unknown，不报坏），**不打印 api_key**。
  当前生产 config 未配这三条 → 退出码 2 并提示粘贴格式（实测）。


## 未覆盖（明确 unknown，不写成完成）

- 三家 preset 的**真实调用额度与错误文案均未实测**（无 api_key）。README 已写明
  「2026-11-29 核对，均未带 key 实测过真实额度」。
- `qiniu` 截止日存在 11-30 / 12-31 两套口径，README 已标「需每天复核」。
- 生产 `config.providers[]` **尚未添加**这三条（没有 key）：装配路径本身已验证可用，
  缺的只是凭证。
- F7 的倍率在真实样本攒满 10 条后才有值，当前生产是 `samples=0`。

## 回滚

三处改动互相独立、均为追加字段/新增文件：回滚 = `git checkout -- internal/provider/provider.go
internal/server/guardrail.go README.md` 并删除三个新测试文件 + 本目录。无数据迁移、无配置变更。

## 2026-11-30 追加二（国产大厂：能接的两家 + 不能接的两类）

- 新增 preset `tokenhub`（腾讯）：`https://tokenhub.tencentmaas.com/v1`，OpenAI 兼容。
  旧混元平台 2026-09-30 已下线，官方迁移公告给的 base_url 就是这条。免费包按模型发
  （HY 2.0 Think/Instruct 50 万、GLM-5 100 万、Deepseek-v3.2 50 万、kimi-k2.5 50 万、
  MiniMax-M2.5 100 万；90 天；活动截至 2026-12-31），每个主账号限领一次 → FreeForm=赠送、OneShot。
- 新增 preset `bailian`（阿里）：`https://dashscope.aliyuncs.com/compatible-mode/v1`。
  每模型 100 万 tokens / 90 天，需实名，仅华北2（北京）地域；额度按模型独立、不互通；
  「免费额度用完即停」默认关，必须在控制台先开（否则耗尽自动转按量计费）。
- 端点可达性（无 key 实测）：两家 `/v1/models` 均 401 —— 域名通、只差凭证。
- **华为云 MaaS 不做 preset**：有免费额度（每预置模型 200 万 tokens），但调用域名按
  服务单独下发（`infer-modelarts-<region>...`），**没有统一 base_url**，preset 填不出
  一个通用地址；只能按控制台给的 url + model 走显式 provider 配置。
- **OrcaTerm 不接**：它是腾讯云的网页终端产品，AI 助手是产品功能（基础版约 20 次/日、
  专业版 100 次/日），**没有公开 API**。拿它的网页会话去反代属于绕开产品边界，违反服务
  条款且有封号风险，明确不做。
- 测试同步：`TestPresetsCoverThreeForms` 扩到 5 家（含新增两家的 form/reset 断言）、
  `TestFreeSpecKnownLimitSerialized` 的「全未知」名单扩到 5 家、
  `TestNormalizeProvidersFreePresets` 表加两行（tokenhub models=1、bailian models=2）。
  门禁：`go test ./...` 全绿、`pre-commit -Fast` 11/11。
## 2026-12-01 追加三（U3 回填：端点复核，凭证仍 unknown）

- 工具就绪：`scripts/check-free-lanes.ps1` 新增 `-Probe`（不要 key，只验 base_url 活不活）；
  同批修掉三处硬伤（`-SkipHttpErrorCheck` 是 PS7 参数、本机只有 5.1；config 只写 preset
  时没有 base_url 字段被判假跳过；preset 表与 provider.go 漂移无告警）。详见
  `.harness/changes/feat-m0-runner-and-lane-probe/summary.md`。
- 2026-12-01 复核（**无 key**，`-Probe` 实跑）：
  - `qiniu` HTTP 200 —— 目录可匿名列出 92 个模型；4 个 free 模型
    （`qiniu/conatus-free`、`z-ai/glm-4.5-air-free`、`moonshotai/kimi-k3-free`、
    `nvidia/nemotron-3-ultra-550b-a55b0-free`）**均仍在目录中**（观察，非承诺）。
  - `xfyun` / `zhipu` / `tokenhub` / `bailian` 均 HTTP 401 —— 端点活着，**只缺凭证**。
  - 结论状态：**凭证 = UNKNOWN**（不是「不可用」）。`-Chat` 与服务端 `/models` 带 key 实测
    仍未做，等 key；拿到后跑
    `powershell -NoProfile -File scripts/check-free-lanes.ps1 -Config <cfg> -Chat`。
- 生产 config 尚未写入三条新 preset（`tokenhub`/`bailian`；`qiniu`/`xfyun`/`zhipu` 亦未配）：
  `D:\yg-gateway\config.json` 目前无 `providers` 段，属于**未配置**而非故障。
