# 扩展「保存密码」回归测试

复现并防止「登录/注册成功后不弹保存框」这类问题（坚果云即为典型案例）。

## 为什么需要它

坚果云登录/注册是**服务端 POST 表单**：点「登录」→ 页面跳转，扩展原先在 `submit` 里
异步问桌面端要列表、再弹确认框，等结果回来页面已经在卸载，弹窗永远看不到。
这里用真实 Chromium 加载一个复刻其结构的页面，验证扩展的捕获与跨页提示链路。

## 运行

```bash
cd test/extension
npm i playwright-core        # 只装驱动，复用本机已装 Chrome
node run-test.js
```

浏览器查找顺序：`LP_CHROME` 环境变量 → Playwright 缓存里的 Chromium → 需自行指定系统 Chrome，例如：

```bash
LP_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" node run-test.js
```

## 覆盖场景

| 场景 | 夹具 | 期望 |
|---|---|---|
| POST 表单登录后跳转 | `site/login.html` → `/home.html` | 目标页弹出「保存密码」，账号/密码来自上一页 |
| 无 `<form>` 的 AJAX 登录 | `site/ajax.html` | 原地 600ms 内弹出保存框 |
| 注册页（账号 + 密码 + 确认密码） | `site/signup.html` | 取第一个密码框与邮箱，不误取确认框 |
| 扩展自动填充后提交 | `site/ajax.html` | 不再提示保存扩展自己填的凭据 |
| 图形验证码流程 | `site/captcha.html` | 只弹一次，点击阶段不重复弹 |

扩展侧通过桩替换 `chrome.runtime` / `chrome.storage`，`SAVE_PASSWORD` 的载荷记录在
`window.__saved` 供断言；脚本按真实扩展的 `document_end` 时机注入。
