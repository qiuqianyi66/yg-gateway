// 跨平台调用 PowerShell 脚本：Windows 用 powershell(5.1)，其它平台用 pwsh。
// 为什么需要：package.json / playwright.config 里写死 `pwsh` 时，没装 PowerShell 7 的
// Windows 机器（例如本机）跑 `npm test` 会直接失败 —— 面板冒烟等于从未跑过。
// 可用 E2E_PSHELL 覆盖。
import { spawnSync } from 'node:child_process';

const ps = process.env.E2E_PSHELL || (process.platform === 'win32' ? 'powershell' : 'pwsh');
const args = process.argv.slice(2);
if (args.length === 0) {
  console.error('usage: node scripts/ps-run.mjs <script.ps1> [args...]');
  process.exit(2);
}
const r = spawnSync(ps, ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', ...args], { stdio: 'inherit' });
if (r.error) {
  console.error('[ps-run] 启动失败：' + r.error.message);
  process.exit(2);
}
process.exit(r.status ?? 1);