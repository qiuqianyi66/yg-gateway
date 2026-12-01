// V3-6 面板冒烟 E2E 配置。
// 测试实例：scripts/e2e-server.ps1 在 %TEMP%\yg-e2e 起一个隔离网关
// （端口 7864，api_key=e2e-test-key，零账号池 → 不触上游），与生产 7863 完全隔离。
import { defineConfig, devices } from '@playwright/test';

// Windows 上不一定装了 PowerShell 7（本机只有 5.1）：写死 `pwsh` 会让 webServer 起不来，
// 于是 `npx playwright test` 直接失败 —— 面板冒烟在无 pwsh 的机器上等于没跑过。
// 这里按平台取可用的那个，也允许用 E2E_PSHELL 覆盖。
const PS_SHELL = process.env.E2E_PSHELL || (process.platform === 'win32' ? 'powershell' : 'pwsh');

export default defineConfig({
  testDir: './tests',
  timeout: 30_000,
  expect: { timeout: 10_000 },
  // 面板共用同一测试实例且互有轮询：串行单 worker，避免互相干扰。
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: 'http://127.0.0.1:7864',
    // 固定浅色：面板 theme=auto 跟随 prefers-color-scheme，不固定会随系统漂移
    // （panel-spec 真机验证踩过：两张"不同主题"截图字节相同）。
    colorScheme: 'light',
    trace: 'retain-on-failure',
  },
  webServer: {
    command: PS_SHELL + ' -NoProfile -File scripts/e2e-server.ps1',
    cwd: __dirname,
    url: 'http://127.0.0.1:7864/panel/',
    reuseExistingServer: false,
    timeout: 30_000,
    stdout: 'pipe',
  },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'] } },
  ],
});
