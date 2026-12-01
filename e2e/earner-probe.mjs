// earner-probe.mjs — F8 earner 单点探测（WorkBuddy 成长中心），只取证、不硬闯。
//
// 为什么单独一支：F8 的判据是「无头 Windows 上拿到**可核验证据**（截图 + DOM 文本）」，
// 不是「脚本 print 了一句成功」。所以这里只做三件事：打开页面、存证据、判登录态。
// **默认不点任何按钮**：签到是副作用动作，先看清页面再决定（要试就显式加 --click-signin）。
// 需要人工验证码/扫码时，把状态报成 needs_human 并停下 —— 不猜、不重试、不绕过。
//
// 前置：目标 Chrome profile **没有被占用**（Chrome 必须退出，否则 Cookies 被独占，
// 连读都读不到；实测 `FileShare.ReadWrite` 也打不开 `Default\Network\Cookies`）。
//
// 用法（在 e2e/ 下解析依赖，用 D:\nodejs24\node.exe 跑）：
//   node e2e/earner-probe.mjs --profile "%LOCALAPPDATA%\Google\Chrome\User Data\Default"
//   node e2e/earner-probe.mjs --profile <dir> --click-signin
//   node e2e/earner-probe.mjs --profile <dir> --url https://www.workbuddy.cn/profile/growth-center
//
// 产物（默认 artifacts/manual-tests/earner-<时间戳>/，已 gitignore）：
//   before.png / after.png（--click-signin 时）/ dom-before.txt / dom-after.txt / probe.json

import { chromium } from '@playwright/test';
import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';

const args = process.argv.slice(2);
function flag(name, def = null) {
  const i = args.indexOf('--' + name);
  if (i === -1) return def;
  const next = args[i + 1];
  return next && !next.startsWith('--') ? next : true;
}

const profile = flag('profile');
const url = flag('url', 'https://www.workbuddy.cn/profile/growth-center');
const headless = flag('headless', 'true') !== 'false';
const clickSignin = flag('click-signin', false) === true;
const stamp = new Date().toISOString().replace(/[:.]/g, '-').slice(0, 19);
const outDir = flag('out', path.join(process.cwd(), 'artifacts', 'manual-tests', 'earner-' + stamp));

if (!profile || profile === true) {
  console.error('缺 --profile（已登录 WorkBuddy 的 Chrome profile 目录；Chrome 必须先退出）');
  process.exit(2);
}

const evidence = {
  started_at: new Date().toISOString(),
  url_requested: url,
  profile_dir: profile,
  headless,
  click_signin: clickSignin,
  login_state: 'unknown',      // observation | unknown —— 不做「猜测成功」
  signals: [],
  steps: [],
  error: null,
};

function classify(text) {
  const t = (text || '').replace(/\s+/g, ' ');
  const loggedOut = /扫码登录|手机号登录|请登录|登录后查看|立即登录/.test(t);
  const loggedIn = /积分|成长值|签到|余额|我的权益|每日任务/.test(t);
  if (loggedOut && !loggedIn) return { state: 'logged_out', why: '页面出现登录入口文案' };
  if (loggedIn && !loggedOut) return { state: 'logged_in', why: '页面出现积分/签到文案' };
  if (loggedIn && loggedOut) return { state: 'ambiguous', why: '登录与积分文案同时出现（可能是弹层）' };
  return { state: 'unknown', why: '既无登录入口也无积分文案（页面结构可能变了，或未加载完）' };
}

async function snap(page, tag) {
  const domFile = path.join(outDir, `dom-${tag}.txt`);
  const pngFile = path.join(outDir, `${tag}.png`);
  const text = await page.evaluate(() => document.body ? document.body.innerText : '');
  await writeFile(domFile, text, 'utf8');
  await page.screenshot({ path: pngFile, fullPage: true });
  const title = await page.title();
  const finalUrl = page.url();
  const step = { tag, title, url: finalUrl, dom_file: domFile, png_file: pngFile, chars: text.length };
  evidence.steps.push(step);
  return { text, step };
}

const browserCtx = await (async () => {
  await mkdir(outDir, { recursive: true });
  return chromium.launchPersistentContext(profile, {
    channel: 'chrome',           // 用真实 Chrome（复用其登录态/cookie 加密）
    headless,
    viewport: { width: 1440, height: 900 },
    args: ['--no-first-run', '--no-default-browser-check'],
  });
})();

try {
  const page = browserCtx.pages()[0] ?? await browserCtx.newPage();
  const resp = await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 45000 });
  evidence.steps.push({ tag: 'goto', status: resp ? resp.status() : null });
  // 站点是 CSR：等网络静默一会儿再看，但设上限——不因为一个慢请求把探测挂死
  await page.waitForLoadState('networkidle', { timeout: 15000 }).catch(() => evidence.signals.push('networkidle 超时（继续取证）'));
  await page.waitForTimeout(1500);

  const before = await snap(page, 'before');
  const cls = classify(before.text);
  evidence.login_state = cls.state;
  evidence.signals.push('登录态判读：' + cls.state + '（' + cls.why + '）');

  if (clickSignin) {
    // 只点文本完全匹配 签到/立即签到/领取 的可见按钮；点不到就报 unknown，不猜选择器
    const candidate = page.getByRole('button', { name: /^(签到|立即签到|领取|立即领取)$/ }).first();
    const visible = await candidate.isVisible().catch(() => false);
    evidence.signals.push('签到按钮可见=' + visible);
    if (visible) {
      await candidate.click({ timeout: 10000 });
      await page.waitForTimeout(2500);
      const after = await snap(page, 'after');
      const cls2 = classify(after.text);
      evidence.signals.push('点击后判读：' + cls2.state + '（' + cls2.why + '）');
      // 结果只记录「页面文本变化 + 截图」，是否签到成功由人复核截图判定（不自称成功）
      evidence.clicked = true;
    } else {
      evidence.clicked = false;
      evidence.signals.push('未找到可见的签到按钮：可能签过了 / 活动未开 / 需人工（needs_human）');
    }
  }
} catch (err) {
  evidence.error = String(err && err.message ? err.message : err);
} finally {
  await browserCtx.close().catch(() => {});
  evidence.finished_at = new Date().toISOString();
  await writeFile(path.join(outDir, 'probe.json'), JSON.stringify(evidence, null, 2), 'utf8');
}

console.log(JSON.stringify({
  out_dir: outDir,
  login_state: evidence.login_state,
  signals: evidence.signals,
  error: evidence.error,
}, null, 2));
process.exit(evidence.error ? 1 : 0);
