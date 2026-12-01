# feat-regression-s9-contract（新增 S9 响应契约；顺手抓住一个自造的假观测）

日期：2026-12-01　状态：已落 11 条断言并通过；x-api-key 基线 401 已如实记录

## 为什么

S2/S7 只看**状态码**和 `[DONE]`：`internal/server` 把响应字段改坏时，状态码照样 200、
`[DONE]` 照样有，客户端却会在解析时炸。入站侧恰恰是最常改的包（今天站侧就在改它），
所以需要一个**字段级**的契约节。

## 新增 S9（`scripts/yg-regression-test.py`）

11 条断言，只断言**实测过**的 OpenAI 兼容不变量：

| 断言 | 实测值（2026-12-01） |
|---|---|
| 顶层字段齐备 | `choices/created/id/model/object/usage` |
| `object == chat.completion` | ✅ |
| `id` 非空字符串（≥8 字符） | `a822f7cad22c…`（32 位十六进制） |
| `created` 是整数 | ✅ |
| `choices` 非空数组 | len=1 |
| `message.role == assistant` / `content` 是字符串 | ✅ / ✅ |
| `finish_reason` 属于已知集合 | `length`（本次 max_tokens=16，属预算不足的正常表现） |
| `usage` 三件套齐全且为整数 | prompt=73 / completion=16 / total=89（另附 `credit=0`） |

**刻意不做的事**：不断言 `id` 前缀（实测是裸 32 位十六进制，不是 `chatcmpl-*`）、不断言
`model` 回显格式（实测 `cn:wb-lite` → 回显 `wb-lite`，去掉了前缀与成本后缀）。这两个是
**现状而非契约**，写死只会制造假红；要改得先跟站侧确认语义。

## 建这条时踩到并修掉的假观测（值得记）

第一版把「只带 x-api-key」写成 `request(..., headers={"x-api-key": key})` —— 而 `request()`
**无条件加 `Authorization: Bearer`**，于是打印出 `HTTP 200`，与手工探针拿到的 `401` 相矛盾。
真因是我的观测方式把被测对象污染了。改成自己拼 `urllib` 请求、只放 `x-api-key` 一个头：

```
[obs] 仅 x-api-key 鉴权（不带 Authorization）: HTTP 401 code=invalid_api_key —— P0-1 待修项；修好后应为 200
```

这条同时对上了手工探针（`x-api-key` 单独 → 401 `invalid_api_key`；`Authorization: Bearer` → 200），
**也就是 P0-1（Anthropic SDK 接不进来）的修复前基线**。

## 怎么验证

```
python scripts/yg-regression-test.py --auto-free-model -n 2 --skip S3,S4,S5,S6,S7,S8
→ S9 11 条全 PASS，[obs] usage/credit 与 x-api-key 基线各一行
→ PASS 16 | FAIL 0 | SKIP 0，exit 0
```

## 回滚

删 `s9_contract` 与主流程里那一行调用即可；S1–S8 不受影响。

## 未覆盖

- **流式契约**：S7 只验 `[DONE]` 收尾与 5/5 完成，不校验每个 `delta` 的字段形状（待补）。
- **R8 上游报文**（`wb2api-<ms>` conversationId、`chatcmpl-wb2api` 哨兵、三段式 UA）：入站 API
  **观察不到**，只能靠出站抓包或代码审查 → 现状是 **unknown，不是"没有检查"**。不要再拿
  inbound 的 `id` 去反推 R8。
