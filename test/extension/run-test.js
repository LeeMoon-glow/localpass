// 用 Playwright 复现「坚果云登录/注册不拦截保存」的三个场景。
// 直接注入 content_script.js，并用桩替换 chrome.runtime / chrome.storage。
const http = require('http');
const fs = require('fs');
const path = require('path');
const { chromium } = require('playwright-core');

const SITE = path.join(__dirname, 'site');
const EXT = path.join(__dirname, '..', '..', 'browser-extension');
// 优先用 playwright 自带浏览器；没有的话用系统 Chrome
const CHROME = process.env.LP_CHROME ||
  (process.env.HOME + '/Library/Caches/ms-playwright/chromium-1228/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing');

const server = http.createServer((req, res) => {
  const url = req.url.split('?')[0];
  if (req.method === 'POST') {
    // 模拟坚果云：POST /d/login | /d/signup → 302 到目标页
    const dest = url.startsWith('/d/signup') ? '/welcome.html' : '/home.html';
    res.writeHead(302, { Location: dest });
    res.end();
    return;
  }
  const file = path.join(SITE, url === '/' ? 'login.html' : url);
  if (!fs.existsSync(file)) { res.writeHead(404); res.end('nf'); return; }
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
  res.end(fs.readFileSync(file));
});

// 注入桩：模拟扩展环境
const stub = `
  window.__saved = [];
  window.__fetched = [];
  const cb = (fn, v) => setTimeout(() => fn && fn(v), 5);
  const lpStub = {
    runtime: {
      getURL: (p) => '/webauthn_inject.js',
      lastError: undefined,
      sendMessage(msg, done) {
        if (msg.type === 'FETCH_PASSWORDS') { window.__fetched.push(msg.domain); return cb(done, { success: true, data: window.__existing || [] }); }
        if (msg.type === 'SAVE_PASSWORD') { window.__saved.push(msg.payload); return cb(done, { success: true }); }
        if (msg.type === 'VERIFY_AUTH') return cb(done, { success: true });
        return cb(done, { success: false, error: 'n/a' });
      },
    },
    storage: {
      local: { get: (k, fn) => cb(fn, {}) },
      onChanged: { addListener() {} },
    },
  };
  try {
    Object.defineProperty(window, 'chrome', { value: lpStub, configurable: true, writable: true });
  } catch (e) {
    window.chrome = lpStub;
  }
`;

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${ok ? '' : '  → ' + detail}`);
}

(async () => {
  await new Promise((r) => server.listen(8899, '127.0.0.1', r));
  const browser = await chromium.launch({ executablePath: CHROME, headless: true });

  async function newPage() {
    const ctx = await browser.newContext();
    const page = await ctx.newPage();
    await page.addInitScript({ content: stub });
    // 真实扩展在 document_end 注入，这里同样延迟到 DOMContentLoaded，语义对齐
    const cs = fs.readFileSync(path.join(EXT, 'content_script.js'), 'utf8');
    await page.addInitScript({ content: `document.addEventListener('DOMContentLoaded', function () {\n${cs}\n});` });
    page.on('pageerror', (e) => console.log('  [pageerror]', e.message));
    page.on('console', (m) => { if (m.type() === 'error') console.log('  [console]', m.text()); });
    return { ctx, page };
  }

  // ---- 场景 1：服务端 POST 表单登录（坚果云真实形态），提交后跳转 ----
  {
    const { ctx, page } = await newPage();
    await page.goto('http://127.0.0.1:8899/login.html');
    await page.fill('#login_email', 'alice@example.com');
    await page.fill('#login_password', 'pw-jgy-123');
    await Promise.all([
      page.waitForNavigation({ waitUntil: 'load' }).catch(() => {}),
      page.click('#login-button'),
    ]);
    // 跳到 home.html 后，暂存的凭据应在这一页弹确认
    const dialog = page.locator('#lp-allow');
    const appeared = await dialog.waitFor({ state: 'visible', timeout: 5000 }).then(() => true).catch(() => false);
    check('POST 跳转后仍弹出「保存密码」', appeared, '未在目标页看到确认框');
    if (appeared) {
      const text = await page.evaluate(() =>
        Array.from(document.querySelectorAll('*'))
          .filter((el) => el.shadowRoot && el.shadowRoot.textContent.trim())
          .map((el) => el.shadowRoot.textContent)
          .join(' ')
      );
      check('确认框显示的是登录页账号', text.includes('alice@example.com'), '账号未带过来: ' + text.slice(0, 120));
      await dialog.click();
      await page.waitForTimeout(300);
      const saved = await page.evaluate(() => window.__saved);
      check('点击「允许」后写入账号+密码',
        saved.length === 1 && saved[0].username === 'alice@example.com' && saved[0].password === 'pw-jgy-123',
        JSON.stringify(saved));
    }
    await ctx.close();
  }

  // ---- 场景 2：无 <form> 的 AJAX 登录框，页面不跳转 ----
  {
    const { ctx, page } = await newPage();
    await page.goto('http://127.0.0.1:8899/ajax.html');
    await page.fill('#acct', 'bob@example.com');
    await page.fill('#pwd', 'pw-ajax-456');
    await page.click('#go');
    const appeared = await page.locator('#lp-allow').waitFor({ state: 'visible', timeout: 5000 }).then(() => true).catch(() => false);
    check('无 form 的 AJAX 登录也能弹「保存密码」', appeared, '点击登录后没有出现确认框');
    if (appeared) {
      await page.locator('#lp-allow').click();
      await page.waitForTimeout(300);
      const saved = await page.evaluate(() => window.__saved);
      check('AJAX 场景账号密码正确',
        saved.length === 1 && saved[0].username === 'bob@example.com' && saved[0].password === 'pw-ajax-456',
        JSON.stringify(saved));
    }
    await ctx.close();
  }

  // ---- 场景 3：注册页（账号 + 密码 + 确认密码），跳转后保存 ----
  {
    const { ctx, page } = await newPage();
    await page.goto('http://127.0.0.1:8899/signup.html');
    await page.fill('#signup_email', 'newbie@example.com');
    await page.fill('#signup_password', 'pw-signup-789');
    await page.fill('#signup_retypepwd', 'pw-signup-789');
    await Promise.all([
      page.waitForNavigation({ waitUntil: 'load' }).catch(() => {}),
      page.click('#signup-button'),
    ]);
    const appeared = await page.locator('#lp-allow').waitFor({ state: 'visible', timeout: 5000 }).then(() => true).catch(() => false);
    check('注册页跳转后弹出「保存密码」', appeared, '未出现确认框');
    if (appeared) {
      await page.locator('#lp-allow').click();
      await page.waitForTimeout(300);
      const saved = await page.evaluate(() => window.__saved);
      check('注册只取第一个密码框 + 邮箱',
        saved.length === 1 && saved[0].username === 'newbie@example.com' && saved[0].password === 'pw-signup-789',
        JSON.stringify(saved));
    }
    await ctx.close();
  }

  // ---- 场景 4：自动填充后提交，不应再提示保存自己填的凭据 ----
  {
    const { ctx, page } = await newPage();
    await page.addInitScript({ content: `window.__existing = [{ id: 'x1', type: 'password', title: '坚果云', username: 'carol@example.com', password: 'pw-existing', url: 'https://www.jianguoyun.com/d/login' }];` });
    await page.goto('http://127.0.0.1:8899/ajax.html');
    await page.fill('#acct', 'carol@example.com');
    await page.fill('#pwd', 'pw-existing');
    // 模拟扩展填充标记
    await page.evaluate(() => { const p = document.getElementById('pwd'); p.dataset.lpFilled = '1'; });
    await page.click('#go');
    await page.waitForTimeout(1500);
    const dialogOpen = await page.locator('#lp-allow').isVisible().catch(() => false);
    check('扩展填充过的凭据不再重复提示保存', !dialogOpen, '仍然弹出了保存确认框');
    await ctx.close();
  }

  // ---- 场景 5：表单内 submit 按钮 + 站点拦下提交（验证码流程），只弹一次 ----
  {
    const { ctx, page } = await newPage();
    await page.goto('http://127.0.0.1:8899/captcha.html');
    await page.fill('#login_email', 'dave@example.com');
    await page.fill('#login_password', 'pw-captcha-000');
    // 验证码遮罩挡住按钮，用脚本点击（等价于用户通过遮罩前点过登录）
    await page.$eval('#login-button', (el) => el.click());
    await page.waitForTimeout(1600);
    const dialogs = await page.evaluate(() =>
      Array.from(document.querySelectorAll('*'))
        .filter((el) => el.shadowRoot && el.shadowRoot.querySelector('#lp-allow')).length
    );
    check('验证码流程只弹一次保存框（点击不重复弹）', dialogs === 1, '实际弹窗数: ' + dialogs);
    await ctx.close();
  }

  await browser.close();
  server.close();

  const failed = results.filter((r) => !r.ok);
  console.log(`\n${results.length - failed.length}/${results.length} 通过`);
  process.exit(failed.length === 0 ? 0 : 1);
})();
