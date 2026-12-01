# feat-e2e-prod-panel-smoke（生产面板只读冒烟：真实数据下验渲染）

日期：2026-12-01　状态：对生产 :7863 实测 1 passed（2.4s）；无 key 时整组 SKIP（不算通过）

## 为什么

上一轮把隔离实例的面板冒烟跑通了，但那份用的是**空池**（零账号、零积分）。空池只能验结构
与空态，验不出「有真实数据时会不会渲染出 `NaN` / `undefined` / `[object Object]`」——
而这恰恰是面板最常见的 bug 类型，也是用户每天真正在看的东西。

## 新增

1. `e2e/tests/prod-panel.spec.ts`：对**真实实例**做只读检查 —— 密钥门自动弹出 → 真实 key 登录 →
   八视图逐个切换（可见 + 标题 + hash）→ 每个视图的可见文本**不得出现 `NaN`/`undefined`/
   `[object Object]`** → 账号池有真实内容 → 全程无 `pageerror`/`console.error`。
   **不点任何写入型按钮**。
2. `e2e/playwright.prod.config.ts`：**不起 webServer**（直接打已在跑的实例，默认 :7863，
   可用 `E2E_PROD_BASE` 覆盖），`testMatch` 只匹配 prod spec —— 避免为了查生产去抢排练用的 7864。
3. `package.json` 增加 `test:prod` 脚本。

凭据走环境变量 `E2E_PROD_KEY`，**不入库**；没设就 `test.skip`（跳过 ≠ 通过）。

## 怎么验证

```
# 无 key（纪律：跳过而不是绿）
cd e2e && npx playwright test --config playwright.prod.config.ts
→ 1 skipped

# 有 key（从 D:\yg-gateway\config.json 读入内存，不打印）
→ ok 1 生产面板：密钥门 → 登录 → 八视图 → 真实数据无 NaN/undefined (2.4s)
  1 passed
```

## 价值

- 今天之前，真实数据下的面板渲染在本机**没有任何机器检查**；现在一条命令（约 3 秒、零上游调用）。
- 「跳过 ≠ 通过」写进了机制：没有 key 时报告是 `skipped`，不会伪装成绿灯。

## 未覆盖

- 只读：写入型交互（改配置、加 key、删除账号）**有意不覆盖** —— 那是要真改生产状态的动作。
- 不做视觉回归（像素比对）：面板主题会随系统漂移，字节比对会假红（见 panel-spec 旧坑记录）。
- 依赖已在跑的生产实例；换版窗口期间跑它会撞上服务短暂不可用，属预期。