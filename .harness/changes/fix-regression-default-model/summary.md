# fix-regression-default-model（回归默认模型下线 + 零积分车道换新）

日期：2026-12-01　状态：已修并实测通过（15/15，Δ积分 0）

## 为什么

跑生产回归 `python scripts/yg-regression-test.py --skip S4` 时探针失败：

```
[probe] cn:hy3 ×0 失败 status=400 code=model_forbidden
       回退到 cn:deepseek-v4.1-flash ×0.11（⚠️ 付费模型 ×0.11，会耗积分）
```

默认模型 `cn:hy3 ×0` **已被上游下线**（`model_forbidden`）。脚本随即自动回退到付费模型，
那次整轮回归白白烧掉约 12 credits —— 而「零积分车道」正是这个脚本存在的理由。

## 换哪个：三个候选都实测过

`/v1/models` 当时 20 个模型里带 `×0` 的只有 `cn:hy4flash-free ×0`；另有未标倍率的 `cn:wb-lite`。
各打一发（小 `max_tokens`，前后读 `/status` 求和）：

| 候选 | HTTP | finish_reason | content | Δ积分 | 可用? |
|---|---|---|---|---|---|
| `cn:hy4flash-free ×0` | 200 | `length` | **0 字符** | 0 | ✗ 空回答 |
| `cn:wb-lite` | 200 | `stop` | 31 字符 | 0 | ✓ |
| `cn:deepseek-v4.1-flash ×0.11`（旧回退） | 200 | stop | 正常 | 0.11/次 | 付费，仅回退用 |

`cn:hy4flash-free` 的 200 + 空 content 正是**推理预算被吃满**那一类（`finish_reason=length`），
拿它当健康基线会把「空回答」判成通过 —— 所以**不能**用它，即便它确实不扣积分。

## 改了什么

`scripts/yg-regression-test.py`：

- `DEFAULT_MODEL`：`cn:hy3 ×0` → `cn:wb-lite`。
- 头部用法注释写清三条实测事实（hy3 已下线 / hy4flash-free 空回答 / wb-lite 可用），
  免得下一个人再把默认值改回已下线的模型。**判据未动**（仍是 S1–S8 的 PASS/FAIL）。

## 怎么验证

- `python scripts/yg-regression-test.py --skip S4` → **PASS 15 | FAIL 0**，退出码 0，
  两条独立证据：
  - 换模型前（旧默认+回退付费）：15/15，但烧掉约 12 credits；
  - 换模型后（新默认 `cn:wb-lite`）：15/15，**credits 10311 → 10311，Δ=0**。

## 顺带观察（未改，属运维事实，需要人拍板）

- `/status`：4 个账号里 **3 个是 paused**（0250aab9 / 838f8334 / d5f22fff，合计约 5,534 credits
  闲置），实际只有 `269f9704` 一个在承载（credits 4,782）。
- 后果可量化：S8「8 线程 × 2 请求」状态分布 `{429:1, 503:9, 200:6}` —— **单号在飞上限**
  把并发打成 503。三个号闲置还是恢复，是策略决定，不由脚本改。

## 回滚

`DEFAULT_MODEL` 改回任意值即可，无行为耦合；若改回 `cn:hy3 ×0` 会立刻退化成
「探针失败 → 自动烧付费积分」。
