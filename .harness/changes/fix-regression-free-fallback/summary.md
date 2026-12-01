# fix-regression-free-fallback（回归失败时先找免费车道，并让「单号承载」一眼可见）

日期：2026-12-01　状态：已改并实测（`--auto-free-model` PASS 6/0，exit 0）

## 为什么

两条都是今天实测踩出来的：

1. **默认模型下线会白烧钱**：`cn:hy3 ×0` 变 `400 model_forbidden` 后，旧逻辑**直接回退到付费模型**
   `cn:deepseek-v4.1-flash ×0.11`，一轮回归白烧约 12 credits。而当时池子里就有 2 条可用零积分车道。
2. **单号承载看不见**：`/status` 报 `healthy=1/4`，但 preflight 没打印 `paused`，读起来像
   「1 个健康、其余在冷却」。实际是 **3 个号被人工 paused**（约 5,534 credits 闲置），
   S8 并发 16 请求因此打出 9 个 503 —— 这是池子容量，不是网关 bug，但必须让人一眼认出。

## 改了什么（`scripts/yg-regression-test.py`）

- 新增 `probe_model()`：探一发并**取 content**。判据从「HTTP 200」收紧为「200 **且 content 非空**」
  —— 空回答不能当健康基线（2026-12-01 踩过：`max_tokens=16` 下 13 个模型都"空"，那是预算被
  thinking 吃满，不是缺陷；所以这条判据必须带 `max_tokens` 语境，脚本里已注明）。
- 新增 `pick_free_model()` / `list_free_candidates()`：从 `/v1/models` 里挑 `×0` 或无倍率候选，
  逐个 probe（200 + 非空 content 才算），**先试免费，全不通才回退付费**并保留付费警告。
- 新增 `--auto-free-model`：忽略默认模型，直接挑一条实测可用的免费车道。
- 手动 `--model` 失败时**不再只说"确认模型名"**，改为同时列出当前免费候选，便于换车道。
- preflight 增打印 `paused=N`；当 `healthy < total` 时给一行明确告警（含「实测 S8 会出多个 503」）。

## 怎么验证

```
python scripts/yg-regression-test.py --auto-free-model -n 5 --skip S3,S4,S5,S6,S7,S8
→ [probe] 自动选定免费车道 cn:hy4flash-free ×0
→ [preflight] healthy=1/4 cooling=0 disabled=3 paused=3
   ⚠️ 仅 1/4 个账号在承载（paused=3 disabled=3）…
→ S1/S2 全 PASS，S2 100% 200 5/5，PASS 6 | FAIL 0，exit 0
```

默认路径（`-n 2`，不指定模型）也复测通过：`[probe] cn:wb-lite OK`，exit 0。

## 回滚

三处新增都是**加法**：删 `--auto-free-model` 参数、把 probe 段还原成「失败即回退 FALLBACK_MODEL」。
判据（S1–S8 的 PASS/FAIL）一个字没动。

## 未覆盖

- 免费候选只试前 4 个（`max_try=4`），且按 `/v1/models` 返回顺序 —— 顺序变了可能选到别的车道，
  但只要是「200 + 非空 content」就算通过，不影响回归可信度。
- 「空回答 = 不可用」只在 probe（无显式 `max_tokens`）时成立；S2/S7 仍按各自既有判据，
  如需覆盖「上游低预算」场景要另加用例。
