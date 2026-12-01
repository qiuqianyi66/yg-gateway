// 生产面板只读冒烟配置：**不起 webServer**（直接打已在跑的实例），只跑 prod-panel.spec.ts。
// 与 playwright.config.ts 分开的原因：那份会起隔离测试实例（7864），而对生产做只读检查
// 不该顺带去抢排练用的 7864。
import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './tests',
  testMatch: 'prod-panel.spec.ts',
  timeout: 45_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: process.env.E2E_PROD_BASE || 'http://127.0.0.1:7863',
    colorScheme: 'light',
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});