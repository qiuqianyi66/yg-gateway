# fix-model-tier-suggest 变更摘要

需求：无独立 PRD——按 AGENTS.md「一行修复不配 PRD」豁免。改动是**只加建议、不改路由**：
错误响应多一句「同档位换哪个」，不改任何请求/响应形状。
分级：L2（业务逻辑，但无协议与数据模型变更）
ADR：无（不满足「难逆转 / 未来读者会困惑 / 有真实权衡」三条件——回滚即 git checkout）

---

## 一、改了什么

| 文件 | 作用 / 改动 |
|---|---|
| `新增：internal/server/modeltier.go` | 四个同档位模型组（强推理/代码/轻量/长文本）+ `SuggestModelFallback`，只做建议 |
| `修改：internal/server/chatflow.go` | `finalErrorOf` 的 `modelBlock.Blocked` 分支追加 `; try: cn:xxx, cn:yyy` |
| `新增：internal/server/modeltier_test.go` | 纯函数 7 例 + 端到端 2 例（hint 必须带建议 / 未知模型不得编造） |

**背景**：11102 时原有 hint 只有 `try another model`，但池里同档位另一个模型往往完全可用
（2026-12-02 实测：`kimi-k3.1-pro` 被 11102 时 `glm-5.3` 仍可用且得分更高）。
档位依据 `docs/research/m1/m1-round18-model-matrix-2026-12-02.md` 的 17 模型矩阵。

**没做的（明写，免得下轮重提）**：

- **不改路由**：没有自动 fallback。`rotateAndServe` 返回 false 后仍按原逻辑报错，
  只是 hint 更可执行。自动换模型重跑需要重建 `chatRun`，属独立评审范围。
- **不做 `auto` 模型**：静态规则路由未落地（见 `docs/research/gateway-downstream-optimization.md`）。
- **不做截断重试**：流式路径已发出无法重试，非流式才可行，未在本轮范围。
- **不读 `/v1/models` 动态档位**：目录只有名字与倍率，档位是能力判断，必须来自评测。

## 二、怎么验证的

| 验证 | 命令 | 结果 |
|---|---|---|
| 目标单测 | `go test ./internal/server -run "SuggestModelFallback\|FinalErrorOfCarriesTierSuggestion\|FinalErrorOfNoSuggestion" -count=1` | PASS（7 子例 + 2 端到端） |
| 全量测试 | `go test ./... -count=1` | **29 ok + 3 no test，0 fail**（含 `internal/server` 12.7s） |
| 格式 | `gofmt -l ./cmd ./internal` | 无输出 |
| 快速门禁 | `scripts/pre-commit.ps1 -Fast` | 11/11 全过（build/vet/边界/棘轮/治理/预算/R6） |

**负向探针**：`TestFinalErrorOfNoSuggestionForUnknownModel` 用的就是负向断言——
`not-a-model` 不得产出 `; try: `。它已进单测常驻，不是临时探针。

**未验证**：真实 11102 触发下的 hint 文本（需要再造一次模型锁，会写 6h 负缓存，本轮不做）。
端到端用 `pool.ModelBlockStatus{Blocked:true}` 直接构造，覆盖的是同一段代码。

## 三、未完成 / 待补（诚实清单）

- [ ] 自动 fallback（换同档位模型重跑）——requires：`chatRun` 可重建的装配点评审
- [ ] `auto` 静态路由 —— requires：确认 DSH 是否愿意显式请求 `auto`
- [ ] 截断重试 —— requires：确认 DSH 是否走流式（走流式则该方案不适用）

## 四、怎么回滚

纯源码改动，无数据/状态变更：

```
git checkout -- internal/server/chatflow.go
rm internal/server/modeltier.go internal/server/modeltier_test.go
```

`auths/`、`state.json`、生产二进制均未触碰，回滚不涉及部署动作。

## 五、Learning

根因：错误提示只说了「换个模型」，没说「换哪个」——把可行决策留给了调用方去猜。
档位知识已经存在于矩阵报告里，但没进代码，所以每次 11102 都要人再查一遍。
