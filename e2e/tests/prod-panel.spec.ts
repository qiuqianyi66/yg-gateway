// 生产面板只读冒烟：对**真实实例**（默认 :7863）做一次「登录 + 八视图 + 真实数据渲染」检查。
//
// 与 smoke.spec.ts 的分工：那份跑隔离空池实例（7864），验的是**结构与空态**；
// 这份跑真实数据，验的是**有账号/有积分时面板会不会渲染出 NaN / undefined / 空白**，
// 这类 bug 在空池上是看不见的。
//
// 只读：只做密钥门、登录、视图切换和文本断言，不点任何写入型按钮。
// 需要真实 key，从环境变量取；没给就整组跳过（不入库任何凭据）。
import { test, expect, Page } from '@playwright/test';

const KEY = process.env.E2E_PROD_KEY || '';
const TITLES: Record<string, string> = {
  accounts: '账号池',
  usage: '用量',
  packages: '积分构成',
  taskscenter: '任务中心',
  models: '模型与档位',
  keys: 'API Key 管理',
  config: '配置',
  logs: '运行日志',
};

function watchErrors(page: Page) {
  const errs: string[] = [];
  page.on('pageerror', (e) => errs.push('pageerror: ' + e.message));
  page.on('console', (m) => {
    if (m.type() !== 'error') return;
    const t = m.text();
    if (t.startsWith('Failed to load resource')) return; // 401 是密钥门必经路径
    errs.push('console: ' + t);
  });
  return errs;
}

test.skip(!KEY, '未设置 E2E_PROD_KEY（生产只读冒烟跳过，不当作通过）');

test('生产面板：密钥门 → 登录 → 八视图 → 真实数据无 NaN/undefined', async ({ page }) => {
  const errs = watchErrors(page);
  await page.goto('/panel/');

  // 1. 未带密钥 → 门自动弹出
  await expect(page.locator('#keyVeil')).toBeVisible();

  // 2. 真实密钥登录
  await page.fill('#keyInput', KEY);
  await page.click('#btnKey');
  await expect(page.locator('#keyVeil')).toBeHidden();

  // 3. 账号池统计条有真实数据（不是占位 "-"）
  await expect(page.locator('#ttl')).toHaveText('账号池');
  await expect(page.locator('#sHealthy')).not.toHaveText('-');

  // 4. 八视图逐个切换：可见 + 标题 + hash
  for (const [v, title] of Object.entries(TITLES)) {
    await page.click(`.nav a[data-view="${v}"]`);
    await expect(page.locator('#view-' + v)).toBeVisible();
    await expect(page.locator('#ttl')).toHaveText(title);
    await expect(page).toHaveURL(new RegExp('#' + v + '$'));

    // 5. 每个视图的可见文本都不得出现 NaN / undefined / [object Object]
    //    （真实数据下最常见的渲染 bug；空池实例上测不出来）
    const text = await page.locator('#view-' + v).innerText();
    expect(text, `${v} 视图出现渲染占位符`).not.toMatch(/\bNaN\b|\bundefined\b|\[object Object\]/);
  }

  // 6. 账号池里至少有一行真实账号（生产当前 4 个）
  await page.click('.nav a[data-view="accounts"]');
  const accountText = await page.locator('#view-accounts').innerText();
  expect(accountText.length).toBeGreaterThan(20);

  // 7. 全程无 JS 报错
  expect(errs).toEqual([]);
});