# 变更说明 — LocalPass

## v2.1.16 — 工程：CI 与三平台自动发版（2026-12-10）

应用行为与 v2.1.15 完全一致，这一版只动流水线与仓库整理。

| 项 | 内容 |
|---|---|
| `ci.yml` | push `main` / PR 跑 gofmt、`go vet`、`go test ./...`、扩展静态检查与版本一致性；外加一次完整 Linux 打包（构建冒烟） |
| `release.yml` | 打 tag → `guard`（tag ↔ `appVersion` ↔ 扩展 manifest 三方对账）→ 单测 → macOS dmg / Windows NSIS / Linux deb / 扩展 zip 并行 → 汇总 `SHA256SUMS`、按 CHANGELOG 生成说明并建 Release |
| `scripts/check-version.sh` | 版本号对账，可传 tag；README 里的版本过期只告警不阻断 |
| `scripts/package-extension.sh` | 产物按版本命名，校验 zip 内 `manifest.json` 在顶层、图标与脚本齐全，打印 sha256 |

同时修掉几个会让 CI 直接红的坑（都是真跑一轮 GitHub Actions 才暴露的）：

- **Linux 要有 gtk3 / webkit2gtk 的 `-dev` 包**：`wails build` 带 `desktop,production` 标签时，`wails/v2/pkg/assetserver/webview` 是 cgo，直接 `pkg-config --cflags gtk+-3.0 webkit2gtk-4.0`；只装 `build-essential` 会报 `Package gtk+-3.0 was not found in the pkg-config search path`。注意单跑 `go build -tags webkit2_40` 不会暴露它（文件集不同），必须用 `wails build` 验。
- **gcc 也必须有**：wails 强制 `CGO_ENABLED=1`，即使依赖树里一个 cgo 包都没有，`runtime/cgo` 也会进构建。
- **`//go:embed all:frontend/dist` 要求目录存在**：干净克隆会直接编译失败 → 保留 `frontend/dist/.gitkeep` 白名单。
- **`.gitignore` 的 `dist/` 没锚定**：把 `frontend/dist` 一起忽略了 → 改成 `/dist/`。
- **Windows 的 `makensis` 装完要在当步可用**：`GITHUB_PATH` 只对后续 step 生效，`choco install nsis` 之后还得改 `$env:Path`，否则同一步的 `makensis -VERSION` 直接「不是可识别的命令」。
- `package-windows.ps1` 改用无 BOM 写 `wails.json`（Windows PowerShell 5.1 的 `Set-Content -Encoding utf8` 带 BOM，wails 用 Go 解析会失败）。

macOS 那格默认不跑：本账号的 `macos-14` job 会被立即取消，注解是 `The configuration 'macos-14-arm64-us-default' is not supported`（账号没有 macOS runner 资格）。所以该 job 用 `if: vars.ENABLE_MACOS_RUNNER == 'true'` 默认跳过，`publish` 也不把它放进 `needs`（needs 里有跳过/取消的 job 会把发版一起带下去）。拿不到 dmg 时 Release 照发，说明里的下载表按实际资产生成；dmg 用本地 `./scripts/package-macos.sh` 出包后手动上传。账号开通 macOS runner 后加仓库变量 `ENABLE_MACOS_RUNNER=true` 即可恢复自动出包。

全仓过了一遍 `gofmt`，并在 CI 里设为阻塞检查。

## v2.1.15 — 确认框 10 秒倒计时后自动收起（2026-12-10）

v2.1.13 为了不让保存被静默丢弃，把确认框改成了「一直挂着」。现在按需求加回自动收起，但**倒计时是可见的**：

| 位置 | 行为 |
|---|---|
| 标题栏 | 标题右侧显示剩余秒数（`10s` → `9s` → …），再右边是 `×` |
| 数到 0 | 卡片淡出移除；**暂存与工具栏角标保留**，点开图标仍可「从登录暂存补存」 |
| 提前操作 | 点「保存 / 不保存 / ×」或按 Esc 立即停止计时 |
| 通行密钥弹窗 | 同样 10 秒；超时可视为取消，向页面回传 `User cancelled`（原先是悬空等超时） |

四处弹窗（保存密码、创建通行密钥、使用通行密钥、转交系统）统一 `timeoutMs: 10000`。

验证（真实扩展 + 隔离服务，1280×800）：

| 时刻 | 读数 | 卡片 | 暂存 |
|---|---|---|---|
| 出现 | `10s` | 1 | 有 |
| +3.2s | `6s` | 1 | 有 |
| +6.4s | `3s` | 1 | 有 |
| +10.6s | — | 0（已收起） | **仍有**（角标不灭） |
| 点 `×` | — | 立即 0 | 仍有 |

单测 `TestSaveDialogCountdownAutoclose`：`timeoutMs: 10000` 至少 4 处、存在 `id="lp-countdown"`、`setInterval` 按秒刷新，且禁止退回 45 秒。

## v2.1.14 — 通行密钥弹窗的按钮文案按场景走（2026-12-10）

通行密钥（Passkey）的确认框复用了「保存密码」那个弹窗，而按钮文案是写死的「不保存 / 保存」——
所以「是否使用此密钥登录」的框上出现了「保存」，语义完全错位。

| 场景 | 之前 | 现在 |
|---|---|---|
| 创建通行密钥 | 不保存 / 保存 | **取消 / 创建** |
| 使用通行密钥登录（单条） | 不保存 / 保存 | **取消 / 使用此密钥** |
| 未找到 Passkey，转交系统 | 不保存 / 保存 | **取消 / 转交系统** |
| 保存密码（不受影响） | 不保存 / 保存 | 不保存 / 保存 |

另外两处一并修正：

- **`×` / Esc 的语义分场景**：保存流程里是「稍后再说」（暂存保留）；通行密钥流程里必须真的取消并回传 `User cancelled`，否则页面的 WebAuthn 请求会一直悬着等超时。
- **Passkey 选择器进场动画**：原用 `requestAnimationFrame` 改 `opacity`，而后台标签页会暂停 rAF → 选择框永远停在 `opacity:0`，用户什么都看不到。改为纯 CSS 动画，与保存弹窗同一套右栏样式（320px、圆角、阴影）。

验证（`postMessage` 模拟注入脚本发出的三类请求，真实扩展 + 隔离服务）：

| 请求 | 按钮 |
|---|---|
| `LP_WEBAUTHN_CREATE_REQ` | 取消 / **创建** |
| `LP_WEBAUTHN_GET_REQ`（库中 1 条 passkey） | 取消 / **使用此密钥**，正文「以 pk_user 身份登录 127.0.0.1？」 |
| `LP_WEBAUTHN_GET_REQ`（库中无 passkey） | 取消 / **转交系统** |

三个弹窗都停靠右侧、无遮罩、带 `×`。

新增单测 `TestPasskeyDialogUsesSceneLabels`：守住文案可配置、三处场景文案、`×` 回传取消、选择器不回到 rAF。

## v2.1.13 — 确认框不再自动消失（2026-12-10）

审计日志给出了决定性证据：`192.168.2.1` 累计 **35 次 `Fetch Passwords`、0 次 `Save Password`**；
而同一时段 `dash.cloudflare.com` 在 19:24 有过一次成功的 `Save Password`。
说明「抓取 → 鉴权 → 写入」这条链路是通的，凭据也确实被捕获了（诊断里 `暂存 有` 可证），
**唯一断点是那张确认框从来没被点过**。

原因很朴素：内网后台登录后页面会整页重载，用户注意力在页面上，而卡片 45 秒后自己静悄悄收了，
于是「什么都没发生」—— 连失败日志都不会有，因为请求根本没发出。

| 位置 | 改法 |
|---|---|
| 确认框 | 去掉 45 秒自动关闭，改为**一直挂在右上角**，直到用户点「保存 / 不保存 / ×」或按 Esc |
| 兜底 | 已有的角标（绿色 `1`）与「从登录暂存补存」保持不变，即使关了卡片也能补回来 |

代价与取舍：卡片会一直存在，但它停靠在右上角、无遮罩、不拦截页面点击，且随时可关闭；
比「静默丢失一次保存」便宜得多。

新增单测 `TestSaveDialogDoesNotAutoClose`：禁止再出现 `timeoutMs: 45000`。

## v2.1.12 — 确认框默认停在右上角，多个依次往下排（2026-12-10）

| 位置 | 改法 |
|---|---|
| 定位 | 不再自己 `position:fixed; top:50%`。改为挂进提示宿主（宿主本身已是 `fixed; top:20px; right:20px`）的普通竖向流，因此**默认就在右上角** |
| 排列 | 容器 `display:flex; flex-direction:column; align-items:flex-end; gap:10px`，多个确认框按产生顺序**一个接一个往下排**，右边缘对齐；与 toast 共用同一条右栏，互不覆盖 |
| 遮挡 | 整条右栏 `pointer-events:none`，只有卡片本身可点；无遮罩、不压暗页面 |
| 兜底 | 宿主若被站点样式压成 0 尺寸，退化为 `fixed; right:16px; top:20px` 自行定位 |

顺带修掉两个会让确认框「少弹 / 多弹」的捕获缺陷：

- **静默捕获吃掉提交流程**：密码框 `blur` 会先静默抓一次（为避免反复打扰），随后点「登录」时的非静默捕获因 3 秒去重直接返回 —— 确认框永远不弹。现在非静默触发会把这次捕获「升级」为提示。
- **同一凭据弹两张卡**：`blur` 静默捕获、点击、`pagehide` 三条路都能走到 `offerSave`，右栏会叠出内容完全相同的两张卡。现在同一凭据 5 秒内只弹一张。

验证（模拟两个独立登录块，连续触发两次）：

| 检查项 | 结果 |
|---|---|
| 卡片数量 | 2 张（修复前 3 张：`user_a` 重复） |
| 位置 | 第 1 张 `top=20`，第 2 张 `top=236`，`left=918`（视口 1280），右边缘对齐 |
| 顺序 | 上 → 下 = 产生顺序（`user_a` → `user_b`） |
| 遮罩 | 页面背景仍 `rgb(241, 245, 249)`，未压暗 |
| 页面可操作 | 左下角页面按钮 `elementFromPoint` 命中自身 |

单测更新：`TestSaveDialogIsRightRailWithoutOverlay` 改为守住竖向流布局与同凭据去重，并禁止退回自行 `fixed` 定位。

## v2.1.11 — 确认框改成标准模态外观（仍停靠右侧、不遮挡页面）（2026-12-10）

位置上一条要求已经改成右侧停靠、无遮罩，但外观还是「一块深色卡片」。这一版把外观做成正经模态框，
同时保留「不压暗页面、不阻断操作」这两个约束。

| 区域 | 内容 |
|---|---|
| 标题栏 | 左侧 `🛡️ 保存密码 / 更新密码`，右侧 `×` 关闭；底部细分隔线、浅色底 |
| 正文区 | 「LocalPass 是否保存此账号？账号: … 站点: …」独立留白，行高 1.6 |
| 按钮区 | 右对齐「不保存 / 保存」，顶部分隔线、略深底色 |
| 尺寸 | 宽 340px（窄屏 `100vw-32px`），圆角 14px，双层阴影 |

语义上把「关闭」和「不保存」分开：

- **`×` / Esc** = 稍后再说：只收起 UI，**不清暂存、不标记已处理**，工具栏角标继续亮着，下次进站还能再问
- **「不保存」** = 明确拒绝：清暂存 + 标记已处理 + 熄灭角标
- 45 秒无人处理同 `×` 的行为（只收起）

验证（1280×800，真实扩展 + 隔离服务）：

| 检查项 | 结果 |
|---|---|
| 结构 | 标题栏、`×`、正文、按钮区齐全；按钮文案 `不保存 / 保存` |
| 位置 | `x=922..1264`（视口 1280），`342×206`，右侧垂直居中 |
| 遮罩 | `rgba(0,0,0,0)`；页面背景仍 `rgb(241,245,249)`；右下角页面按钮 `elementFromPoint` 命中自身 |
| 点 `×` 后 | 弹窗消失，`pending` 仍在、`handled` 为空 → 角标不会误灭 |

新增单测 `TestSaveDialogModalChrome`：守住 `id="lp-x"`、标题栏分隔线、Esc 处理，并禁止把 `×` 写成等同「不保存」。

## v2.1.10 — 保存确认框统一停靠右侧，不再遮挡/压暗页面（2026-12-10）

早期为了避免「用户看不见提示」，把确认框改成了居中模态 + 半透明遮罩。副作用是整页被压暗、
视觉上像「网站被锁住了」，而这恰恰是内网后台最容易被误判成故障的观感。

| 位置 | 改法 |
|---|---|
| 确认框 | 由居中模态改为**右侧停靠**：`position:fixed; right:16px; top:50%`，垂直居中，卡片宽 320px（窄屏时按 `100vw-32px` 收缩） |
| 遮罩 | 整块去掉，`background:transparent`；容器 `pointer-events:none`，只有卡片本身 `pointer-events:auto` |
| 提示一致性 | 保存确认、密码已保存/失败的 toast、Passkey 选择器现在都在右侧，不再一处居中一处右上 |

验证（1280×800 视口，真实扩展 + 隔离服务）：

| 检查项 | 结果 |
|---|---|
| 卡片位置 | `x=902..1264`（视口宽 1280），垂直居中 `y=305..495` |
| 遮罩背景 | `rgba(0, 0, 0, 0)`（无压暗）；页面背景仍是 `rgb(241, 245, 249)` |
| 容器指针事件 | `none`；右下角页面按钮 `elementFromPoint` 命中自身且可点击 |
| 保存 | 点「保存」后入库 `ui_user` |

新增单测 `TestSaveDialogIsRightRailWithoutOverlay`：禁止回到带遮罩的居中写法，并守住四点样式。

## v2.1.9 — 「有暂存但没入库」的闭环：角标 + 从暂存补救（2026-12-10）

用户提供的诊断结果是决定性证据：`192.168.2.1` 上 **内容脚本已注入、密码框 1 个（已填 0 个）、暂存 有、库中 0 条**。
这说明凭据在「点登录那一刻」已经抓到手并暂存了，但页面里的确认框没被点到/被整页重载干掉，
于是 sessionStorage 里留着一份永远没写进库的凭据 —— 而登录后的页面上密码框已清空，
连「保存当前页面账号」都查不到东西。

| 位置 | 改法 |
|---|---|
| 工具栏角标 | 捕获到凭据就 `chrome.action.setBadgeText("1")` + 绿色底，页面之外给一个不会被打断的提示；保存成功/拒绝后自动熄灭。启动时若发现残留暂存也会点亮 |
| 弹窗 | 「保存到 LocalPass」在页面里查不到密码框时，向内容脚本要 `LP_TAKE_PENDING`，用登录时暂存的那份写入，提示写明「（取自登录暂存）」 |
| 内容脚本 | 新增 `LP_TAKE_PENDING` / `LP_CLEAR_PENDING`；`clearPending` 同步熄灭角标 |
| 确认框 | 挂到 `<html>` 而不是 `<body>`：部分内网后台登录成功后会整块重写 body；渲染后再量一次尺寸，若被 `transform/zoom` 压成 0 宽则重新挂载 |
| 重弹间隔 | 页面每次加载都允许提示一次（原 `RE_OFFER_GAP` 2 分钟被站点重绘吃掉后就再也等不到下一次），同页 5 秒防抖 |

验证（模拟内网后台：`<li>` 包裹的输入框、无 `form`、`<div class="login-btn">` 点击后清空字段并整页跳转）：

| 指标 | 结果 |
|---|---|
| 登录后密码框已填数 | 0（模拟真实重载） |
| 页面确认框 | 出现 1 个；即便被站点干掉，角标仍为 `1` |
| 角标 | 捕获后 `1`，保存后空 |
| 弹窗补救 | `已保存：r_user2 @ 127.0.0.1:8899（取自登录暂存）` |
| 库中 | 条目落盘可回查 |

新增单测 `TestExtensionPendingRecoveryPath` 守住暂存取用、角标与弹窗兜底三处链路。

## v2.1.8 — 内网/路由器站点的登录按钮识别 + 一键诊断（2026-12-10）

针对「192.168.2.1 这类局域网站点存不进去 / 不显示」的专项排查。先按五种真实登录形态逐一复现，
再修掉其中确实会漏捕获的一种，并把「查不出原因」这件事本身变成一键可报。

| 位置 | 问题 | 改法 |
|---|---|---|
| 点击捕获 | 登录按钮只认 `button / input[type=submit] / [role=button] / a / .btn / .button`。路由器与企业内网后台大量使用 `<div class="login-btn" onclick=…>`、`<img onclick=…>`、`<input type="image">` —— 点击既不暂存也不提示，日志里只留下自动填充时的 `Fetch`，看起来像「什么都没发生」 | 选择器扩到 `input[type=image]`、`[class*="btn"]`、`[class*="button"]`、`[class*="login"]`、`[class*="submit"]`、`[id*="login"]`；文案匹配补上「提交 / 确定」 |
| 弹窗 | 排查只能靠反复猜 | 新增「这个站点为什么没存上？」诊断：一次输出插件版本、内容脚本是否注入、各框架密码框数量与已填数量、`form` 数量、捕获/暂存状态、桌面端 HTTP 状态、该站点已有条目数、待写入队列；可一键复制 |
| 内容脚本 | —— | 新增 `LP_DIAG` 应答，与弹窗诊断配合；`resolveScope` 结果一并回报，便于判断「有密码框但不在 form 里」这类结构 |

验证（隔离服务 + Playwright + 真实扩展，全部落在 IP 主机上，与内网站点同形）：

| 形态 | 修复前 | 修复后 |
|---|---|---|
| `<form>` GET 提交并跳转 | 正常 | 正常 |
| AJAX 登录、不跳转 | 正常 | 正常 |
| 登录框在 iframe 里 | 正常（v2.1.7 已修） | 正常 |
| 无 `form` + `<input type="button" value="登录">` | 正常 | 正常 |
| **无 `form` + `<div class="login-btn">`** | **无提示、不入库** | 弹出确认框 → 入库 `e_user` |

诊断面板实测输出（节选）：`内容脚本: 已注入（top 框架）… 桌面端: HTTP 200 … 库中该站点条目: 5 条`。

新增单测 `TestExtensionDetectsNonButtonLogin` 守住三处选择器与诊断入口。

## v2.1.7 — 覆盖 iframe 内的登录表单，并修掉菜单遮挡按钮（2026-12-10）

用户第三次报「密码还是无法保存」。这一版不再猜提示可见性，而是补上当时确实存在的两处硬缺口，
两处都用真实 Chromium 加载扩展跑通了。

| 位置 | 问题 | 改法 |
|---|---|---|
| 内容脚本 | `content_scripts` 没有 `all_frames`，表单嵌在 iframe 里（路由器 / 企业后台常见）时顶层根本查不到密码框 | 声明 `all_frames: true`；子框架只负责抓取，经后台 `FRAME_CRED` 转给顶层，由顶层统一弹确认框（只有顶层知道整页是否可见） |
| 弹窗手动保存 | `executeScript` 只读主框架，同一个原因造成「没找到已填写的密码框」的假阴性 | `target.allFrames = true`，取第一个真的抓到值的框架；全部落空时报告「扫描 N 个框架、共 M 个输入框」，一次就能定位 |
| 自动填充菜单 | 菜单容器 250px 宽、`pointer-events` 默认 auto，直接压住下方的密码框与「登录」按钮 —— 用户第一下点击被菜单吃掉，按钮毫无反应 | 容器与 `.lp-menu` 改 `pointer-events: none`，只有 `.lp-item` 可点；下方空间不足时翻转显示到输入框上方；菜单内容超高改为内部滚动 |
| 重复提示 | iframe 的 `submit` 与 `pagehide` 会连着触发两次转交，顶层会弹两个确认框 | 子框架每次文档只转一次；顶层对同一凭据 15 秒内只提示一次 |

验证（隔离服务 + Playwright + 真实扩展）：

- iframe 场景：子框架里填 `u_frame` → 弹窗点「保存当前页面账号」→ `已保存：u_frame @ 127.0.0.1:8899`
- iframe 场景：子框架提交登录 → 顶层弹出**一个**居中确认框 → 点「保存」→ 入库 `u_relay`，确认框正常收起（修复前会残留第二个）
- 普通页面（无 iframe）：填 `u_direct` → 直接点提交按钮（不再被菜单拦截）→ 确认框 → 入库
- 回顾：`/api/passwords?domain=127.0.0.1` 依次回查到 5 条，`go test ./core/... .` 全绿

新增单测 `TestExtensionCoversIframes`：守住 `manifest.all_frames`、弹窗 `allFrames: true`、内容脚本 `FRAME_CRED` 三处，缺一个就红。

## v2.1.6 — 保存加了手动兜底，确认框改为居中模态（2026-12-10）

前两版把「保存失败伪装成成功」和「确认框在后台标签里永远不可见」都修了，但用户仍报「还是不行」。
与其继续赌「用户一定看得见页面右上角那张小卡片」，不如给一条不依赖提示的可靠路径。

| 位置 | 改法 |
|---|---|
| 弹窗 | 新增「**保存当前页面账号**」：`chrome.scripting.executeScript` 读取当前标签页里已填写的账号密码，走同一条 `SAVE_PASSWORD` 链路写入；成功/失败原因直接显示在按钮下方 |
| `manifest.json` | 增加 `scripting` 权限（`activeTab` + 现有 `<all_urls>` 已覆盖注入能力，权限面无实质扩大） |
| 页面确认框 | 从右上角小卡片改为**居中模态 + 半透明遮罩**，按钮文案「允许」→「保存」；`wrap` 为 `pointer-events:none`，只有卡片可点，不阻断页面操作，也不依赖 rAF（沿用 v2.1.4 的可见性修复） |
| 权限失败提示 | 浏览器内部页面（`chrome://` 等）直接提示「当前页不支持读取」，不再静默 |

### 验证（隔离服务 + Playwright）

网页标签填 `admin` / 密码并保持活动 → 在扩展弹窗点「保存到 LocalPass」→
弹窗显示绿色 `已保存：admin @ 127.0.0.1:8899`，`/api/passwords` 回查到 `username=admin` 的条目；
截图确认弹窗底部显示「插件版本 v2.1.6」。

## v2.1.5 — 扩展版本握手：一眼看出浏览器跑的是不是旧副本（2026-12-10）

**问题**：v2.1.4 修完可见性后用户仍报「还是不行」。查浏览器扩展存储（`Local Extension Settings/<id>`）发现：
Default profile 里只有 `extension_token`、没有任何 v2.1.4 才写的键，Profile 1 里连令牌都没有 ——
**浏览器里加载的仍是旧文件**。桌面端和 Chrome 对「哪一份扩展在跑」都没有任何校验，
用户以为更新了、实际没有，只能反复试。

### 修法：让扩展自报版本，桌面端对账

| 位置 | 改法 |
|---|---|
| `background.js` | 每个请求加 `X-LocalPass-Ext-Version: chrome.runtime.getManifest().version` |
| `core/server.go` | `guard` 在**通过准入后**记录该版本（`noteExtensionVersion`），暴露 `ExtensionClient(current)` 返回 `{version, seenAt, current, outdated}`；CORS 允许该头 |
| `app.go` | `GetExtensionClientInfo()`：`current` 读内嵌 `manifest.json` 的版本（不用 `appVersion` 代替，避免两者漂移时误判） |
| 插件页 | 「浏览器接入」一行：一致显示绿色 `v2.1.5（与桌面端一致）`；落后显示红字 `v2.1.4 — 浏览器里加载的还是旧副本，请在 chrome://extensions 点「重新加载」（应为 v2.1.5）`；从未接入显示引导文案 |

只有鉴权通过的请求才采信版本号，避免任意页面伪造（`TestExtensionVersionHeaderRequiresAuth`）。

### 验证

- `TestExtensionClientVersionTracking`：未接入 → 不判旧；`2.1.4` vs 期望 `2.1.5` → `outdated=true`；一致 → 不判旧。
- `go test ./core/... .` 全绿；前端 `tsc && vite build` 通过。

## v2.1.4 — 扩展保存失败不再伪装成「已保存」（2026-12-10）

**问题**（用户报「密码没有保存到软件上」）：扩展把**任何**非 2xx 响应都塞进离线队列，
然后回 `{success:true, offline:true}`。页面判 `if (saveRes.success)` 就显示「✅ 已保存此账号」。
于是 401（令牌不对）、403（来源被拒）、400（载荷被拒）全部表现为「已保存」，
而库里什么都没有；离线队列每 5 分钟重试一次同样失败，永远补不上。

现场证据：桌面端 `audit.json` 里只有 `Fetch Passwords`（读取正常），**没有任何 Save 记录，
也没有 DENIED** —— 说明保存请求根本没走到 handler，而读取走的是同一套令牌，
所以问题不在令牌本身，而在「失败被吞掉」这条链路上。

### 修法

| 位置 | 改法 |
|---|---|
| `background.js` 保存 | 按状态码分类：`401/403/400/409` 是**永久失败**，不进队列、直接回 `{success:false, error, status}`；只有 5xx / 锁定 / 网络错误才加密暂存 |
| `background.js` 文案 | 新增 `describeFailure()`：令牌不对、来源被拒、库已锁定、冲突各有明确中文原因 |
| `background.js` 同步 | `syncOfflinePasswords` 剔除永久失败项（否则队列成黑洞），记录丢弃数与原因；队列加上限 200 |
| `content_script.js` | 分支顺序修正：`success && !offline` 才是「已保存」；`success && offline` 提示「已暂存 + 原因，恢复后自动写入」；失败时把原因显示在气泡里（6 秒） |
| `popup` | 新增「待写入桌面端的暂存 / 立即重试 / 最近一次保存未成功：原因」，失败不再只能靠控制台发现 |
| `core/server.go` | `handleSavePassword` 写入失败也记审计（`FAILED` + 错误原文），服务端侧留痕 |
| `background.js` | 增 `SYNC_OFFLINE` 消息，供弹窗手动重试 |

### 验证（隔离环境 + 真实 Chromium + 扩展）

临时 HOME 起独立服务（`--service --no-keyring --addr 127.0.0.1:4865`），扩展副本指向 4865，
用 Playwright 在**扩展页面上下文**里发 `SAVE_PASSWORD`：

| 场景 | 修复前 | 修复后 |
|---|---|---|
| 令牌错误 | `{success:true, offline:true}`（页面显示已保存） | `{success:false, error:"令牌不对或未配对…", status:401}`，**不入队** |
| 令牌正确 | `{success:true}` | `{success:true}`，并把 `last_save_error` 清空 |

服务端侧同时用 curl 验过：预检 204（含 ACAO/ACAM/ACAH）、POST 合法载荷 200 且落盘可回查、
非法 JSON 400、无 Origin 也走令牌校验。`TestSavePasswordFailureIsAudited` 守住失败审计。

### 用户报障的现场追查（同日，并入本版本）

日志里只有 `Fetch Passwords 192.168.2.1 成功`、库里查不到该站点条目。逐层拆：

1. **用真实库核对**：解除钥匙串密钥后只读解密 `vault.dat`，53 条里没有任何 `192.168.2.1` 条目；
   最近一条扩展写入是 12-01。→ 确实没写进去，不是「显示不出来」。
2. **注释了「保存流程」的每一环**：`Fetch` 到达且鉴权通过 → 说明令牌与来源都对；
   `Fetch` 之后没有 `Save` → 说明流程停在「等用户点确认」这一步。
3. **找到两处让确认框「等于不存在」的实现缺陷**：
   - `showToast` / `showConfirmDialog` 都用 `requestAnimationFrame` 把 `opacity: 0` 改成 1。
     **后台标签页会暂停 rAF**，元素永远停在 `opacity: 0`——页面看着什么都没有，日志里只剩一次 Fetch。
     现在入场动画只用 `transform`，`opacity` 恒为 1。
   - 页面不可见时仍然弹窗（用户切走了就永远没人点；45 秒后还挂着）。现在 `document.hidden` 时不弹，
     改为在 `visibilitychange` 回到前台时补弹（3 秒防抖 + 30 秒不重复）。确认框 45 秒无响应只收起 UI，
     **不 markHandled**，pending 保留。
4. **顺带修掉用户名采集**：`guessUsername` 用属性选择器 `input[type="text"]`，
   而 `<input name="username">` 这种不写 `type` 的写法不匹配 → 存进去的条目「账号: 无账号名」。
   改用 IDL 属性 `el.type`（无属性时已经是 `text`）。

端到端验证（隔离服务 + Playwright 真实点击）：本地登录页填 `admin` / 密码 → 提交 → 跳转后弹窗
可见（截图确认）→ 点「允许」→ `/api/passwords` 返回 `username=admin` 的条目。

已知未修：自动填充菜单 `position: absolute` 弹出在输入框下方，输入框下面正好是提交按钮时会盖住它
（菜单挡住时点击会变成「选账号填充」）。测试里靠先点空白关闭绕过，真实页面体验待优化。

### 仍未解决

- 扩展端口仍硬编码 `127.0.0.1:4848`：桌面端改了监听地址就必须同步改 `manifest.host_permissions`
  与 `LP_BASE`，否则连不上（现在至少会明确报「连不上桌面端」而不是假装成功）。
- 离线队列只保存在扩展本地，桌面端解锁后靠 5 分钟轮询 + 弹窗手动重试，没有主动推送。

## v2.1.3 — 配对令牌不再明文显示（2026-12-09）

**问题**：v2.1.2 把令牌做成了准入门槛，但界面把它当普通字符串用：

- 桌面端「浏览器插件」页有「显示」开关，点一下完整 48 位就摊在屏幕上，截图/肉眼即可抄走；
- 前端用 `navigator.clipboard.writeText(token)` 复制，令牌进了渲染进程内存和 DOM，
  devtools 一翻就有；
- 扩展弹窗把已保存的令牌直接 `input.value = token` 回填，弹窗是随时会被截图的界面，
  等于把凭据摆在桌面上。

令牌一旦被抄走，v2.1.2 那两道闸就形同虚设——攻击者拿着正确令牌 + 伪造 `chrome-extension://`
来源（本机脚本可直接设 Origin 头），照样能读全库。

### 修法：完整令牌只存在于 Go 侧

| 位置 | 改法 |
|---|---|
| 接口 | 删掉 `GetExtensionToken`（返回明文）；新增 `GetExtensionTokenMasked`（`前4…后4`）与 `CopyExtensionToken`（后端直接写系统剪贴板） |
| 复制 | 令牌经 `wailsRuntime.ClipboardSetText` 由主进程写入剪贴板，**不进 WebView**；60 秒后自动清空，且只清「内容仍是这枚令牌」的情况，避免误删用户中途复制的东西 |
| 兜底 | Wails 的剪贴板 API 在取不到 frontend 句柄时是 `log.Fatalf`（直接退出进程），所以调用前先探 `ctx` + frontend 句柄；后台服务模式（无窗口）只会得到一条错误提示，不会把进程带走 |
| 轮换 | `RotateExtensionToken` 改为返回脱敏值，生成后不再自动展开明文 |
| 插件弹窗 | 已配对后只显示「已配对」，**连不完整的掩码片段也不显示**；「更换令牌」才出输入框，保存后立刻清空 input，`tokenInput.value` 不再被填入完整令牌；页脚显示 `插件版本 v2.1.3`（`chrome.runtime.getManifest().version`），用来确认浏览器加载的到底是哪一份 |
| 版本 | 扩展 `manifest.json` 从 1.1.0 提到 2.1.3，与桌面端对齐；`chrome://extensions` 里能直接看出新旧 |
| 图标 | 扩展原先没有图标（浏览器显示默认拼图）。现从 `build/appicon.png` 生成 `icons/16/32/48/128.png`，`manifest` 补 `icons` + `action.default_icon`，弹窗顶部 emoji 换成同一枚图标，工具栏/扩展页/弹窗与应用图标一致 |
| 导出 | `ExportExtension` 原来只遍历顶层条目，`icons/` 这类子目录会被 `ReadFile` 失败后 `continue` 掉——导出即丢图标。改为 `fs.WalkDir` 递归复制，并加 `TestWriteExtensionFilesIncludesIcons` 守住 |

脱敏只保留首尾各 4 位：可用来区分「这是哪一枚令牌」，剩余 160 位熵仍不可穷举，
中段一律显示为 `…`。

### 验证

- 单测：`TestMaskExtensionToken`（脱敏后不含中段、长度收敛、短令牌不回显）、
  `TestGetExtensionTokenMaskedFromConfig`（接口返回不等于完整令牌）、
  `TestCopyExtensionTokenWithoutFrontend`（无 frontend 句柄时返回错误而不是 `log.Fatalf`）；`go test ./core/... .` 全绿。
- 前端：`tsc` 通过，`ExtensionView` 已无 `reveal`/`navigator.clipboard` 路径（`grep` 零命中）。
- 打包产物：`build/bin/localpass.app`。

### 仍未解决（已知边界）

- 令牌以明文存在 `config.json`（0600），同一用户下的其它进程可读；
- 剪贴板仍是令牌唯一出口，剪贴板历史类工具可能在 60 秒内抓走；
- 回环仍是明文 HTTP。

彻底收口需要：令牌挪进 Keychain/DPAPI、服务端按扩展 ID 精确白名单（而非 `chrome-extension://` 前缀）、
以及 Unix socket `SO_PEERCRED` / 命名管道 ACL 做进程级身份。

## v2.1.2 — 本地服务收紧准入：来源 + 令牌（2026-12-08）

**问题**：本地服务只监听 `127.0.0.1`，但**没有任何鉴权**，CORS 还是 `*`。也就是说：

- 任意网页只要能访问回环地址，就能 `fetch('http://127.0.0.1:4848/api/passwords?domain=…')` 读走凭据
  （`Access-Control-Allow-Origin: *` 允许跨源读取）；
- 本机任意进程（含恶意软件、伪装成扩展的程序）直接 GET 就能读**明文密码**；
- `/api/save`、`/api/webauthn/*` 同样无鉴权，可被用来写入条目或触发 Passkey 流程；
- `?domain=com` 能绕过「按站点查询」——`hostMatches` 允许「查询域名是条目域名的父域」，
  传个公共后缀就把该后缀下的条目全列出来了。

### 修法：两道闸

| 闸 | 规则 |
|---|---|
| 来源 | 带 `Origin` 的请求必须是扩展来源（`chrome-extension://` / `moz-extension://`）；网页来源一律 **403**，预检也不放行。CORS 只回显扩展来源，删除 `Access-Control-Allow-Origin: *` |
| 令牌 | 除 `/api/status`（只回报运行状态）外，必须带 `X-LocalPass-Token`，与 `config.json` 的 `extensionToken` 做**常量时间比较**；**未配置令牌时一律拒绝**，绝不退化成无鉴权 |

令牌 48 位十六进制，首次启动自动生成；「浏览器插件」页可查看/复制/重新生成（轮换后旧令牌立即失效）。
扩展侧：`lpFetch` 统一附带令牌，弹窗新增「配对令牌」输入框（保存时用一次只读查询校验）。

同时修掉 `domain` 掏库：`hostMatches` 拒绝公共后缀（`com`/`co.uk`/`io`…）、只做域名边界匹配。

### 验证（真实服务 + curl，十项）

| 请求 | 结果 |
|---|---|
| 无令牌 GET `/api/passwords?domain=example.com` | **401** |
| 网页来源 + 正确令牌 | **403** |
| 扩展来源 + 错误令牌 | **401** |
| 扩展来源 + 正确令牌 | 200（1 条） |
| `?domain=com` 枚举 | 200，**0 条** |
| 网页来源 `/api/status` | **403** |
| 无 Origin 的 `/api/status` | 200 |
| 无令牌 POST `/api/save` | **401** |
| 扩展预检 OPTIONS | 204 |
| 网页预检 OPTIONS | **403** |

### 新增测试（共 116 个通过）

- `TestServerGuardRequiresTokenAndExtensionOrigin` / `TestServerGuardStatusIsOpenButNotForWeb` /
  `TestServerGuardWithoutTokenDeniesAll`：准入矩阵。
- `TestHostMatches` 增补公共后缀用例；`TestLocalAPIPasswordsRequiresDomain` 改为端到端验证令牌与来源。

### 升级步骤（必须做一次）

1. 更新桌面端并解锁 → 「浏览器插件」页复制令牌；
2. 重新「提取插件」并在 `chrome://extensions` 重新加载（旧扩展不带令牌会被 401）；
3. 点扩展图标 → 粘贴令牌 → 保存，看到「令牌有效」即可。

> 残留风险：令牌存在 `~/.localpass/config.json`（0600），**同一用户**下的其它进程仍可读取；
> 若要再进一步，可把令牌移入系统钥匙串。另外本机回环流量是明文 HTTP，抓包需要 root 权限。

## v2.1.1 — 长时间运行后界面卡死无响应（2026-12-08）

**现象**：应用跑很久后界面卡死，点击、滚动、切栏目都没反应，只能强杀；进程仍在，`/api/status` 还能回。

**诊断（对运行中进程采样 `sample`）**：不是 Go 也不是 React，**主线程 100% 卡在 WebKit 内部的一把锁上**。

```
com.apple.main-thread                                   ← 主线程，2467/2467 个样本都在这里
  -[NSApplication run]
  _NSCGSDisplayConfigurationDidReconfigureNotificationHandler        ← 显示器配置变化通知
    -[NSWindow _adjustWindowToScreen]
      WebKit::WebPageProxy::windowScreenDidChange
        RemoteLayerTreeEventDispatcher::removeDisplayLinkClient
          DisplayLink::removeClient         → WTF::LockAlgorithm::lockSlow   ← 等锁，park 住
```

同一时刻的 CVDisplayLink 线程持有那把锁不肯放：

```
CVDisplayLink::runIOThread
  DisplayLink::displayLinkCallback
    notifyObserversDisplayDidRefresh
      CVDisplayLink::stop()                 ← 持锁阻塞
```

两边互等，主线程永久 park。Go 和前端 JS 都还活着（所以 `/api/status` 有响应、数据同步还在跑），
但窗口不再重绘、不响应输入 —— 看起来就是「卡死」。触发条件是**显示器配置变化**：插拔外接屏、
改分辨率/刷新率、合盖唤醒、显示器休眠。跑得越久，遇到这类事件的概率越高。

**这层在 WebKit 内部，应用改不了**（Wails 用的是系统 WKWebView，没有关掉 DisplayLink 的开关），
所以做「检测 + 自救」：

| 措施 | 说明 |
|---|---|
| `uiwatchdog.go` | 每 5 秒调一次必须走主线程的 `WindowGetPosition`，3 秒不返回记一次失败；**连续 2 次**失败判定主线程卡死（单次超时可能只是瞬时繁忙，不误杀）。 |
| 自动重启 | 判定后写 `~/.localpass/ui-hang.log`，然后重启自身。**先留一个守护脚本等本进程退出再拉起**——否则旧进程还持着单实例锁，新实例会被判成「第二实例」而退出，应用彻底消失。数据不丢：所有写入都是即时落盘。 |
| 开关 | `LOCALPASS_NO_UI_WATCHDOG=1` 可关闭（调试或排查用）。 |

### 顺带确认的两点（不是卡死原因）

- 日志里 `[server] 无法监听 127.0.0.1:4848（端口可能已被其它实例占用）` = **同时跑了两个实例**
  （多半是 `wails dev` 与已安装版本并存）。两份进程会各自自动同步同一份库、互相 push/pull，
  建议只留一个在跑。
- `Unsolicited response received on idle HTTP channel ... 400 Bad Request` 是 Go HTTP 客户端
  复用连接时收到的多余响应（坚果云 WebDAV 侧返回 400 后连接被复用），只影响那一次请求，与卡死无关。

### 新增测试（共 113 个通过）

- `TestUIHangDetector`：连续 2 次超时才判定卡死。
- `TestUIHangDetectorResetsOnHealthy`：中间恢复健康即清零，避免偶发繁忙累加成误杀。

## v2.1.0 — 「清理占位记录」清完又回来（2026-12-03）

**现象**：点「清理占位记录 31」、确认、提示成功，但回收站里那批 `(已删除·旧版本无快照)` 还在。

**根因：物理删除没有墓碑，被云同步复活**。

操作日志里能看到 31 条 `purge`（说明清理确实执行了），可条目又都在。原因是软删除靠
`DeletedAt` 墓碑在设备间传播，而**彻底清除是把条目整个摘掉**——云端那份旧副本还在，
下一次拉取合并时按 ID 并集又被原样加了回来，`saveAndSyncLocked` 再把它写回本地。
所以「清完立刻是对的，几百毫秒后同步一跑就回来了」。

这不只影响占位记录：**任何「彻底删除」的条目都可能被同步复活**（老缺口）。

### 修法：给物理删除留「已清除」标记

`Vault` 新增 `purgedIds`（ID → 清除时间），`ApplyPurge` 与 `PurgeLegacyPhantoms` 都写入。
`MergeVaults` 合并时：

1. 两边的标记取并集（同 ID 取较晚的清除时间）；
2. 并集里命中的条目**丢弃**，不参与复活；
3. 若对方在清除时间之后又改过该条目（`maxFieldTs > 清除时间`），视为这条 ID 被重新使用，
   标记失效、条目保留；
4. 合并结果继续带着标记上传，云端下次也会拦住。

标记表上限 4000 条（超过丢最老的），避免长期使用无限增长。

### 验证

- 新增测试（共 111 个通过）：
  - `TestPurgeSurvivesSync`：占位记录清除后与旧副本合并，不复活，且结果保留标记；
  - `TestHardDeleteSurvivesSync`：单条「彻底删除」也不会被同步带回来；
  - `TestPurgedIDReusableAfterLaterEdit`：清除后又编辑过的同 ID 条目保留，标记自动失效；
  - `TestPurgedIDsBounded`：标记数量有上限，最老的先丢。
- 用**真实库**离线模拟：清理前 84 条（31 条占位）→ 清理后 53 条、占位 0 → 与清理前的副本合并
  两轮，仍是 53 条、占位 0、标记 31。

## v2.0.9 — 回收站「清理占位记录」一次性入口（2026-12-03）

v1 只记录被删条目的 ID，迁移后每一条都会在回收站里留一行 `(已删除·旧版本无快照)` 的占位记录
（没有网址、账号、密码，也恢复不了）。这类记录往往是一批，逐条点「彻底删除」太麻烦。

**新增入口**：回收站顶栏出现「清理占位记录 N」按钮（仅在回收站里确实存在此类记录时出现），
点击确认后一次性物理擦除全部占位记录，其它条目完全不受影响。

**实现**

| 层 | 措施 |
|---|---|
| `core/store.go` | 新增 `Vault.PurgeLegacyPhantoms`：按 `IsLegacyPhantom` 判定批量擦除，每条留一条 `purge` 操作日志（沿用单条彻底删除的审计口径），返回清掉条数；无命中时是 no-op。 |
| `app.go` | 新增 `App.PurgeLegacyPhantoms() (int, error)`：持锁执行 → 审计 → 落盘并触发同步；`LibrarySnapshot` 增加 `phantomIds`，界面据此显示入口与条数（判定只在后端一处）。 |
| `LibraryView.tsx` | 回收站顶栏按钮 + 二次确认弹窗（说明这些记录没有内容可恢复），完成后 toast 报条数并重载。 |

**安全性**：只删「标题是占位文案 **且** 确实没有任何数据」的条目（`IsLegacyPhantom`）——
用户如果当初编辑过它，就不算占位记录，不会被误删。

### 新增测试（共 107 个通过）

- `TestPurgeLegacyPhantoms`：只清占位记录，真实条目与普通墓碑保留；再次调用为 no-op。

前端验证（脚本化）：回收站 3 行 → 点「清理占位记录 2」→ 确认 → 剩 1 行（真实墓碑），
入口按钮消失，提示「已清理 2 条旧版本占位记录」。

## v2.0.8 — 回收站的数据会“跑到”全部项目/分类里（2026-12-03）

**现象**：在回收站点一条数据、再切回「全部项目」，刚点过的那行会留在列表里（还带着
「删除于 …」副标题）；反复切几次会累积成好几行，直到刷新才消失。

**根因：列表 key 冲突（前端渲染）**。数据里有一条 **ID 重复**的记录（v1 的 `DeletedIDs`
里同一个 ID 记了两次，迁移时照单造出两条同 ID 的占位墓碑）。回收站列表因此出现两行
`key` 相同的节点，React 在 diff 时丢掉了对其中一行的追踪 —— 切换栏目时这一行**不会被卸载**，
而是带着旧内容残留在新列表里。刷新重建整棵树，所以「刷新后正常」。

复现（真实数据 + 真实前端产物，脚本化点击）：

| 轮次 | 计数 | DOM 实际行数 | 残留占位行 |
|---|---|---|---|
| 1 | 50 | 51 | 1 |
| 2 | 50 | 52 | 2 |
| 3 | 50 | 53 | 3 |
| 5 | 50 | 55 | 5 |

计数是 50（数据正确），DOM 却多出行 —— 这正是「多出来的行不是数据、而是没被回收的节点」的证据。

**修法**

| 层 | 措施 |
|---|---|
| 前端 `LibraryView.tsx` | 渲染前给每行算唯一 `key`（同 ID 的第 2 条起补 `#n` 后缀）。渲染不再依赖数据一定干净，从根上杜绝 key 冲突留下的幽灵行。 |
| 数据 `core/dedupe.go` | 新增 `dedupeItemIDs`：加载时把同 ID 的多条按字段级合并成一条（`mergeItem`，不丢信息）。真实库验证：85 条 → 84 条，重复 ID 归零，可见条目仍 50。 |
| 迁移 `core/migrate.go` | `migrateV1ToV2` 处理 `DeletedIDs` 时记已迁移 ID，同一 ID 只造一条占位墓碑，断掉重复 ID 的来源。 |
| 同步 `core/merge.go` | `MergeVaults` 合并后再收敛一次重复 ID，避免脏数据在设备间来回传播。 |

### 新增测试（共 106 个通过）

- `TestVaultFromKeyDedupesDuplicateIDs`：同 ID 两条加载后收敛为一条。
- `TestMigrateDedupesDeletedIDs`：`DeletedIDs` 里的重复 ID 只迁移一条。
- `TestDedupeItemIDsKeepsUnique`：无重复时不改动数据。
- `TestMergeVaultsDedupesDuplicateIDs`：云端/本地自带重复 ID 时，合并结果仍无重复（不会顺同步通道传播）。
- 前端回归（脚本化，用真实库快照）：连续 5 轮「回收站 → 点条目 → 全部项目」后，DOM 行数恒为 50、残留 0。

## v2.0.7 — 「全部项目」里出现「(已删除·旧版本无快照)」的空条目（2026-12-03）

**现象**：全部项目（以及分类视图）里有一条标题为「(已删除·旧版本无快照)」的条目，
点开没有任何网址、账号、密码；回收站里也有它。刷新后依旧存在。

**根因**：这是 **v1 迁移产物**，不是去重/同步问题。

- 旧格式（v1）删除条目时只在一个 `deletedIds` 列表里记 ID，**不保存内容**；
- 升级到 v2 时，`migrateV1ToV2` 只能为每个 ID 生成一行占位记录（标题即
  「(已删除·旧版本无快照)」），并标记为墓碑放进回收站；
- 这种「幽灵墓碑」没有任何数据，但旧代码允许对它执行**恢复**（`RestoreDeleted`）
  或**版本回放**（`RestoreVersion`，会 `DeletedAt = nil`）。一旦被恢复，它就变成一条存活条目，
  于是出现在全部项目/分类里 —— 而它本来就没有内容，看起来就是一行空数据。

**修法**（四道闸，缺一不可）：

| 位置 | 措施 |
|---|---|
| `core/migrate.go` | 新增 `LegacyTombstoneTitle` 常量与 `IsLegacyPhantom()`：标题匹配**且确实没有任何数据**才算幽灵墓碑（用户若真的编辑过它，就按普通条目对待，不会误伤）。 |
| `core/storage.go` | 加载时 `normalizeLegacyPhantoms()` 自愈：历史遗留的「存活幽灵墓碑」重新标回删除，于是只会出现在回收站。 |
| `core/store.go` | `RestoreDeleted` / `RestoreVersion` 拒绝幽灵墓碑，提示「旧版本删除记录留下的占位条目，没有可恢复的内容」。 |
| `core/merge.go` | `mergeDeletedAt` 对幽灵墓碑一律视为已删除，多端同步不会把它「复活」。 |
| `ItemDetail.tsx` | 回收站详情不再给「恢复」按钮，改为说明这是旧版本占位记录，建议「彻底删除」。 |

### 新增测试（共 102 个通过）

- `TestLegacyPhantomCannotBeRestored`：恢复/回放都被拒绝，且不会产生存活条目。
- `TestVaultFromKeyHealsLivePhantom`：已被恢复的脏数据在下次加载时自动落回回收站。
- `TestLegacyPhantomRequiresEmptyData`：有数据的同名条目不判为幽灵墓碑（防误伤）。
- `TestMergeKeepsLegacyPhantomDeleted`：合并不会把幽灵墓碑复活。

真机冒烟：造一份「正常条目 + 存活幽灵墓碑」的库，用真实二进制解锁后，
全部项目只剩正常条目，幽灵墓碑落回回收站（`可见=1 / 回收站=1`）。

## v2.0.8 — 同一站点同一账号的「活条目+墓碑」副本（2026-12-03）

**现象**：回收站里某条数据，在「全部项目」和「分类」里也会出现，刷新后仍在 —— 是同一条目
（同一站点同一账号）在库里同时存在**两条**：一条是墓碑（回收站）、一条是活条目（全部项目），
ID 不同但身份相同（`type|host|username`）。

**根因**：`MergeVaults` 只按 **ID** 合并。本地与云端若各有一条同身份但不同 ID 的条目
（旧版本「删除后再次保存」或双端各建了一条），合并时按 ID 找不到对方，就**原样并集**，
于是活条目和墓碑并存 —— 前端按 ID 去重（v2.0.6/2.0.7）处理不了这种 ID 不同、身份相同的副本。

### 修法：按「身份键」收敛

新增 `core.dedupeByIdentity`，对每个 `type|host|username`：

- 若「活条目」与「墓碑」并存，比较 **删除时间 vs 活条目最新字段时间**：
  - 删除更晚 → 该身份确实已删，丢弃活条目、保留（删除最晚的）墓碑；
  - 字段改动更晚 → 该身份仍在用，丢弃墓碑、保留活条目（多个活条目时字段级合并成一个）。
- 无网址、无账号的条目不参与（没有可靠身份判据，避免误删）。

在两条路径上生效：

1. **加载时**（`VaultFromKey`）：解密后即清理，历史 twin 下次解锁就地消失，UI 立即正确；
2. **同步时**（`MergeVaults`）：合并后收敛，防止 twin 在多端间传播/复活，并随落盘持久化。

### 新增测试（共 106 个通过）

- `TestDedupeByIdentityKeepsTombstone` / `Revives` / `NoConflict` / `SkipsEmptyKey`：收敛规则四个分支。
- `TestMergeVaultsNoIdentityTwin`：合并端到端不产生 twin。
- `TestVaultFromKeyCleansIdentityTwin`：加载即清理。

真机冒烟：造「删除更晚」和「字段改动更晚」两种 twin 库，服务模式解锁后
`/api/passwords` 分别返回空（保留墓碑）与复活条目（保留活条目），符合预期。

## v2.0.7 — 回收站条目仍会出现在全部项目/分类（2026-12-03）

v2.0.6 把列表数据改成一次取全（`GetLibrary`）并加了「切栏目重载」，但反馈里这条还能复现，
于是补上**数据不变式**：同一个条目（同一 ID）在任何时刻只能出现在「全部项目」或「回收站」之一。

### 排查方式

用 `wails dev` 起真实后端（临时 HOME，不动用户的库），Playwright 驱动浏览器跑
「回收站 → 点条目 → 全部项目 → 分类·登录 → 刷新」，每一步同时打印 DOM 行与后端
`GetLibrary` 的原始返回：

- 普通库（1 条存活 + 1 条墓碑）：每一步 DOM 与后端一致，条目始终只在回收站；
- 重复 ID 库（同一条目既是存活又是墓碑）：`GetLibrary` 已把它从存活列表里剔掉，同样不再出现。

结论：渲染层不会凭空造数据，能出问题的只有「同一 ID 同时落进两份列表」这一种形态。

### 改了什么

| 层 | 措施 |
|---|---|
| 前端 | `LibraryView` 在渲染前按 ID 去重：出现在回收站里的 ID，一律从存活列表（全部项目/收藏/最近/分类/体检）中剔除；侧栏计数也用剔除后的数据，避免「列表没有、数字却多一个」。 |
| 后端 | `GetLibrary` 同样按 ID 去重，重复时**以回收站为准**；`VisibleItems`/`DeletedItems` 只在一把锁内算，两份列表必然互斥。 |
| 存储 | `Vault.ApplyCreate` 拒绝创建同 ID 的第二条（早期版本在某些时序下会写出重复 ID，这是「同一条目同时在两个列表」的根源），需要改内容请走 `ApplyUpdate`/`RestoreDeleted`。 |

配合 v2.0.6 的三条（删除后再保存复活原条目、`GetLibrary` 原子取数、切栏目重载），这条路径上的
所有入口都是同一个不变式。

### 新增测试（共 100 个通过）

- `TestApplyCreateRejectsDuplicateID`：同 ID 不再追加第二条，返回已存在条目。
- `TestGetLibraryDedupesDuplicateIDs`：重复 ID 时存活列表剔除、回收站保留。

## v2.0.6 — 回收站条目又出现在「全部项目」里（2026-12-03）

**现象**：在回收站点开一条数据、再切回「全部项目」，这条已被删除的条目又出现在列表里；
详情栏也还是它，看起来像「删除没生效」。

**根因**（数据层，不是渲染）：同一条凭据可以同时以「墓碑（回收站）」和「存活条目（全部项目）」
两种形态存在。三个来源：

| # | 原因 | 说明 |
|---|---|---|
| 1 | 删除后再保存会造副本 | `FindMergeCandidate` 跳过墓碑，于是扩展自动保存 / CSV 导入同一站点同一账号时**新建**一条，旧墓碑仍躺在回收站。回收站里一条、全部项目里一条，同名同账号。 |
| 2 | 列表数据来自两次请求 | 界面分别调 `GetPasswords` / `GetDeletedItems`，中间插进一次删除、恢复或同步合并，两次结果就不是同一份快照 —— 同一条目可能同时出现在两个列表里。 |
| 3 | 切栏目不重载 | 上面的错位结果会一直挂着：切回「全部项目」只换 `view`，不重新取数。 |

**修法**

- **删除后再次保存 = 复活原条目**：`Vault.FindDeletedCandidate` 在墓碑里按「同平台同账号」
  找（多条取最近删除的），`addPasswordWithSource` / `ImportCSV` 命中就恢复该条目并合并新凭据
  （先恢复再 `ApplyUpdate`，历史里留下「恢复」「修改」两条版本）。带原 ID 回来的保存同样走复活。
  这样一条凭据只会有一个 ID、一处记录。
- **一次取全**：新增 `App.GetLibrary()`，在同一把读锁里返回 `{ items, deleted, twinIds }`；
  列表页改用它，两份数据必然来自同一份快照。
- **切栏目重载**：`view` 变化时重新取数，避免停在旧快照上。
- **历史遗留副本可见**：`twinIds` 标出「回收站里这条，全部项目里还有一条相同站点+账号的」，
  回收站详情会提示这是删除后又被自动保存回来的副本，并说明彻底清除要分两步。

### 新增测试（共 98 个通过）

- `TestResaveAfterDeleteRevivesTombstone` / `TestResaveWithSameIDRevivesTombstone` / `TestImportRevivesTombstone`：
  删除后再次保存（不带 ID / 带原 ID / 走 CSV 导入）都复活原条目，不产生副本。
- `TestGetLibrarySnapshotPartitions`：一次快照里两份列表互不相交。
- `TestGetLibraryReportsLegacyTwin`：旧版本留下的副本会被标记出来。
- `TestFindDeletedCandidatePicksNewest` / `TestFindDeletedCandidateIgnoresLive`：墓碑挑选规则（最近删除优先、存活条目不算墓碑）。

## v2.0.5 — Argon2id 参数提到 t=3 / 128 MiB（2026-12-03）

主密码派生的成本提高了约 5.4 倍（实测 22 ms → 119 ms，M 系列 Mac），
离线爆破时每次猜测的代价同比上升。

### 为什么不能只改一个常量

`DeriveKey` 原来是 `argon2.IDKey(pw, salt, 1, 64*1024, 4, 32)` 写死的，文件头里的
`kdf` 字段只作展示、代码从不读取。直接改参数会让**所有已有密码库**在密码正确的情况下
也解不开（派生出的 KEK 变了，槽里的 `wrapped` 就打不开）。

所以分三步：

1. **参数可解析**：新增 `KDFParams` 与 `ParseKDFParams`（支持 `128M` / `65536K` / `1G`）。
   `buildSlot` 把参数名写进槽；读取时按**槽内记录的参数**派生。
   `KDF` 字段为空或解析失败一律回退旧参数 —— 更早的文件可能压根没写这个字段。
2. **新槽用新参数**：新建库、改主密码、新增恢复码都用 `argon2id-3-128M-4`。
3. **老库就地升级**：用主密码解锁成功后，如果密码槽还是旧参数，重新包裹同一把 DEK 并落盘
   （`RefreshPasswordSlot`），升级前备份 `vault.dat.bak.kdf-<ts>`。DEK 不变，所以其它设备的
   密钥槽、云端密文都不用重写；槽的 `ts` 会更新，多端同步时按「取较新」覆盖旧参数槽。

### 兼容性

- **≤2.0.4 的客户端解不开升级后的库**（它们只会按固定旧参数派生）。多设备请一并升级；
  升级前会留备份，必要时可回退。
- Touch ID / 钥匙串解锁拿不到主密码，不会触发升级，留到下次手输密码时再做。
- v1/legacy 文件（密钥由密码直接派生、没有参数字段）仍固定按旧参数读，`EncodeEnvelope`
  也如实写旧参数名，不会误标成新参数。

### 安全加固（顺带）

槽里的 `kdf` 来自文件，属于可被篡改的输入：

- `KDFParams.Sane()` 限定 t 1–16、内存 8 MiB–1 GiB、p 1–64，超范围按旧参数回退，
  避免一个写着 `16G` 的槽让解锁直接 OOM；
- `MergeSlots` 不再采纳本机无法安全派生的槽（不认识的算法或超限参数），
  否则远端一推就把自己锁在门外。

### 新增测试（共 90 个通过）

- `TestKDFParamsStringRoundTrip` / `TestParseKDFParamsRejectsGarbage`：参数名读写与保守拒绝。
- `TestOldParamsSlotStillOpens` / `TestSlotWithoutKDFNameFallsBackToLegacy`：老库、无 `kdf` 字段的库仍可打开。
- `TestRefreshPasswordSlotUpgradesParams`：升级不改 DEK、主密码照旧可用，且旧参数确实解不开新槽。
- `TestAbsurdKDFParamsAreRejected` / `TestMergeSlotsIgnoresUnknownKDF`：篡改参数与未知算法不被采纳。
- `TestUnlockUpgradesLegacyKDFParams`（应用层）：解锁后文件头变成新参数、数据与 `vid` 不变、留了可回退的备份。
- `TestNewVaultUsesCurrentKDFWithoutBackup`：新库直接是新参数，不会多出备份文件。

## v2.0.4 — 去掉 macOS 标题栏（2026-12-03）

窗口顶部那条只有「localpass」字样的原生标题栏去掉了，内容直接顶到窗口上沿。

- 用 `mac.TitleBarHiddenInset()`：隐藏标题、全尺寸内容视图，左上角只保留红绿灯按钮（与 VS Code / Safari 观感一致）。
- 顶部让位：侧栏 `padding-top: 42px`，列表/详情/设置页标题各自留出 26–40px，内容不会被窗口按钮压住。
- 拖动区域补回来了：没有标题栏后窗口只能靠标记元素拖动，已给品牌区、列表标题行、详情头、页面标题、解锁页加上
  `--wails-draggable: drag`，按钮/输入框等交互元素显式 `no-drag`（否则落在拖动区里点不动）。
- 平台判断用 `index.html` 里的同步脚本（UA 含 Macintosh 才加 `titlebar-inset` 类），避免先按原生标题栏排版再跳一下。
- Windows / Linux **保持原生边框**：这两个平台没有「只隐藏标题、保留窗口按钮」的等价能力，
  强行 Frameless 会让窗口既拖不动也关不掉（要做得先自绘最小化/最大化/关闭三个按钮）。

## v2.0.3 — 服务模式改为一键切换（2026-12-03）

**问题**：服务模式只能从终端敲 `LocalPass --service` 启动，设置页只放了一条「复制命令」的输入框——
普通用户既不知道要粘到哪，也不知道切回界面要 `--stop`。

**现在**：设置页「后台服务」直接切换，不碰终端。

| 操作 | 之前 | 现在 |
|---|---|---|
| 进入服务模式 | 复制命令 → 打开终端 → 粘贴执行 | 点「切换到服务模式」，界面自动关闭 |
| 回到界面模式 | `--stop` 后再启动应用 | 重新打开应用 → 点「停用服务模式（界面接管）」 |
| 密钥从哪来 | 靠 `--remember` / 手动输密码 | 切换时自动写入系统钥匙串 |

### 实现要点

- `service_switch.go`（新增）：`EnterServiceMode` / `ExitServiceMode`。
- **端口交接顺序**：本地接口只有一份监听，切入时必须「先停自己 → 再拉后台 → 探活成功才退出界面」。
  顺序反了的话，后台进程会因端口被占用直接退出，界面却已经停了服务 —— 切换失败且扩展同时失效。
- **探活要核对 pid**：只看 `/api/status` 有响应不够（端口可能被别的程序占着），
  还要确认 `service.pid` 里就是刚拉起的那个进程。
- **失败回滚**：拉不起或探活超时，立刻把界面自己的服务起回来，用户仍有可用的扩展接口。
- **进程分离**：macOS/Linux 用 `Setsid`（脱离会话，界面退出/崩溃都不带走），
  Windows 用 `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP` + `HideWindow`。
- **切回**：SIGTERM → 等进程真正退出 → 重试绑定端口（进程退出与端口释放之间有间隙）。
- 命令行 `--service` / `--status` / `--stop` 全部保留，供脚本、开机自启与排障使用。
- 设置页在「后台进程运行中」时提示：此时在界面里改条目可能和后台进程内存状态互相覆盖，建议先停用。
- 切回界面模式时，如果既没开生物识别、也没开开机自启，就把切换时写入钥匙串的 DEK 删掉 ——
  它只服务于「后台自动解锁」，没有理由长期留在系统钥匙串里。

### 新增测试（共 80 个通过）

- `TestExitServiceModeTakesOverPort`：停掉后台进程（用 `sleep` 冒充）并接管端口；顺带覆盖了僵尸进程的坑。
- `TestExitServiceModeWhenNoDaemon`：没有后台进程时只确保界面服务在跑，不报错。
- `TestEnterServiceModeRequiresUnlock`：锁定时拒绝切换，不把空密钥写进钥匙串。
- `TestServiceStatusDetectsDaemon` / `TestServiceStatusIgnoresStaleState`：状态文件里 pid 活着才算运行中，避免界面一直显示「运行中」。

## v2.0.2 — 同步链路复核（2026-12-02）

对「拉取 → 合并 → 加密 → 推送」整条链路做了一轮复核，修掉 6 个问题（前 5 个都在同步主路径上）：

| # | 问题 | 后果 | 修法 |
|---|---|---|---|
| 1 | `TriggerManualSync` 没有串行化，每次落盘都起独立 goroutine | 同一次写入触发多轮下载/上传（坚果云请求过密直接 403）；多个 goroutine 推送顺序不确定，云端可能短暂退回旧快照 | 新增 `syncMu` 串行化整条链路；后台触发走 `requestSync`，进行中的请求合并成「当前一轮 + 最后补跑一轮」 |
| 2 | 同步只复制了 `activeKey` 切片头 | `Lock()` 会**原地清零** DEK 字节，正在下载的同步会解不开远端，报成「云端文件损坏/不是同一份库」 | 先复制一份 DEK 再上网 |
| 3 | 同步途中锁定并换库没有防护 | 下载回来后仍会把旧库的合并结果写进新解锁的库 | `App.session` 会话序号；同步开始记下，回来时不一致就放弃并提示「已取消（数据未改动）」 |
| 4 | `raw, _ := os.ReadFile(...)` 吞掉错误 | 合并落盘成功但读不回来时，界面照样显示「同步完成」，实际一个字节都没上传 | 显式返回错误 |
| 5 | 解密失败一律报「派生盐不同」 | 本机 v1 / 云端 v2（Touch ID 解锁不会升级）时提示完全指错方向 | `decryptFailureReason` 分三类：格式差异 / 另一份库 / 文件头损坏，各给对应解法 |
| 6 | 移除恢复码只是删槽 | 另一台仍持有旧槽的设备同步时会把恢复码**推回来**，用户以为删掉了其实没有 | 恢复码槽加墓碑（空 `wrapped` + `ts`），删除随 `MergeSlots` 传播 |

同时收紧了本地接口的暴露面（`/api/passwords`）：

- **必须带 `domain`**，不带返回 400 —— 以前不带参数会返回整库，任何能连到本机端口的程序/网页都能一次拿走全部密码；
- 域名匹配从**子串包含**改为**同站或父子域** —— `evil-example.com` 再也匹配不到 `example.com` 的条目；
- 扩展 popup 的状态探测改打 `/api/status`（原先打 `/api/passwords` 只为看状态码，既顺带拉了整库，也会在接口收紧后误判成「未连接」）。

### 新增测试（共 75 个通过）

- `TestSyncIsSerialized`：8 个并发 `TriggerManualSync`，断言同一时刻只有 1 个云端请求（去掉 `syncMu` 会立刻失败，已做变异验证）。
- `TestSyncAbortsWhenSessionChanged`：下载途中锁定并换库，旧会话的结果必须作废，新库不被污染。
- `TestWriteDuringUploadIsPushed`：卡在上传时写入的新条目，必须由补跑的那一轮推上云端。
- `TestVaultKeyRemoveRecoverySurvivesMerge`：移除恢复码后，旧设备的槽不会把它复活。
- `TestHostMatches` / `TestGetPasswordsRequiresDomain` / `TestGetPasswordsFiltersByHost` / `TestLocalAPIPasswordsRequiresDomain`：本地接口的域名门槛与同站匹配。

## v2.0.1 — 信封加密复核修复（2026-12-02）

对 v2.0.0 做了一遍系统性复核（静态检查 + 逐路径走查 + 补测试），修掉 4 个问题：

| # | 问题 | 后果 | 修法 |
|---|---|---|---|
| 1 | 同步时在**解密前**收集远端文件头 | 若某个 provider 上放的是**另一份库**，它的新密钥槽会被并入本机；槽里包的是别人的 DEK，本机主密码随即解出错误密钥，**打不开自己的库** | 只有用本机 DEK 成功解密的那份库才收集头部，才允许采纳槽 |
| 2 | 密钥槽没有时间戳，同步时也不合并 | A 改主密码后，仍用旧密码解锁的 B 一同步就把**旧槽写回云端**，改密被悄悄撤销 | 槽加 `ts`，新增 `VaultKey.MergeSlots`：按类型取较新的槽，仅采纳同 DEK 的远端头 |
| 3 | `SaveVault` 临时文件固定叫 `.tmp` | GUI 与服务模式同时解锁同一份库时会互相踩写 | 临时名带 pid |
| 4 | `CheckCloudVault` 只用 `vid` 判同库 | 本机还是 v1（无 vid）或云端未推送时，会误报「这是另一份库」 | 以「能否用本机 DEK 解开」为准，vid 作为补充 |

另外把「移除恢复码」的 `window.confirm` 换成应用内对话框 —— WKWebView 里原生 confirm 可能直接返回
`false`，表现为点按钮没反应。

### 新增测试（共 67 个通过）

- `TestVaultKeyMergeSlots`：新槽采纳 / 旧槽拒绝 / 同版本不重复 / 恢复码跨设备传播 / v1 头不影响。
- `TestPasswordChangePropagatesAcrossDevices`：A 改密 → 推送 → 仍用旧密码的 B 同步 → 云端仍只认新密码。
- `TestSyncDoesNotAdoptForeignSlots`：异库同步失败后，本机主密码仍有效、数据未被改动、可重新解锁。

---

## v2.0.0 — 信封加密（DEK + 密钥槽 + 恢复码）（2026-12-02）

- 范围：加密格式升级、解锁链路、主密码管理、多端接入
- 影响面：`core/envelope.go`、新增 `core/vaultkey.go`、`core/storage.go`、`app.go`、`service.go`、`SettingsView`、`App.tsx`、`SyncView`
- 数据结构：**文件格式升级到 hv=2**；JSON 正文 schema 不变，条目/历史/OpLog 全部保留

### 为什么改

原来主密码经 Argon2id 直接派生数据密钥，盐在文件头。这带来三个后果：
改主密码要重写整库；密钥只有一个来源，忘了就彻底没了；新设备一旦自己建过库（另一份盐），
与云端就是两个加密域，只能靠复制 `vault.dat` 变通。

### 新格式

```
[MAGIC "LPV1"][HDR_VER=2][HDR_LEN][HDR_JSON{schema,vid,created,slots}][DEK 加密的正文]

slot.password = AES-GCM(Argon2id(主密码, salt_slot), DEK)
slot.recovery = AES-GCM(Argon2id(恢复码, salt_slot), DEK)
```

- **正文用随机 DEK 加密**，密码只负责包裹 DEK：改主密码只重写 32 字节，条目与历史一个字节不动。
- **多密钥槽**：主密码、恢复码各一把钥匙，任一生效即可解锁。
- **`vid` 库标识**：同步前只读明文头就能判断「云端是不是同一份库」，不用先解密。
- **恢复码**：20B 随机 → base32 32 字符，展示为 `XXXX-XXXX-…`，输入时忽略大小写与连字符。

### 新增能力

| 功能 | 说明 |
|---|---|
| 修改主密码 | 设置 → 主密码与恢复码；只需当前密码，立即生效，Touch ID 不受影响 |
| 恢复码 | 一次性展示，可复制；忘记主密码时在解锁页「用恢复码解锁」 |
| 移除恢复码 | 立即失效，之后只能用主密码 |
| 接入云端库 | 同步页「接入云端库」：输入云端库的主密码或恢复码，与本地字段级合并后采用云端 DEK，从此同一份库 |
| 自动升级 | v1/legacy 存量库首次用主密码解锁时自动升级（先备份 `vault.dat.bak.v1-*`，DEK 保持不变，正文不重写） |

### 行为变化

- **钥匙串只在开启生物识别后写入，且改为异步**。之前每次解锁都会同步调用 macOS `security`，
  钥匙串被锁时会阻塞数十秒，表现为「点解锁没反应」（实测复现）。
- 生物识别解锁从钥匙串取的是 DEK，与改密解耦：改主密码后 Touch ID 仍然有效。
- 落盘改为「写临时文件 + rename」原子替换，避免中途断电留下半截密码库。

### 兼容性（重要）

- **升级后旧版本客户端无法读取新文件**（会提示「文件头版本 2 不受支持，请升级」）。多设备需一并升级。
- v1 文件仍可读；读取后自动升级。
- 单一密码库在多端之间不需要再做任何特殊处理；跨库（各自建过库）才需要用「接入云端库」。

### 测试

- `core/vaultkey_test.go`：往返、改密保 DEK、恢复码规范化与错误码、移除槽、v1/legacy 升级、
  两个独立库互不可解（7 个）。
- `envelope_flow_test.go`：初始化即 hv=2、v1 自动升级并留备份、改密后新旧密码行为、恢复码解锁与移除、
  新设备跨库合并（两边数据都在、vid 统一、A 侧能回流）、凭据错误不破坏本地库、锁定后 DEK 清零（7 个）。
- 端到端：用 v1 库启动 `--service`，确认自动升级为 hv=2、备份生成、`/api/passwords` 正常。

---

## v1.3.6 — 修复坚果云「目录不存在时不自动创建」（2026-12-01）

- 范围：WebDAV「对象不存在」的状态码判定
- 影响面：`core/provider_webdav.go`、`app.go`（诊断结论文案）
- 数据结构：无变化

### 原因

坚果云对**父目录不存在**的文件请求返回 **409 Conflict**，而目录探测（PROPFIND）才返回 404：

```
OPTIONS  /dav/LocalPass/            → 200
PROPFIND /dav/LocalPass/            → 404 ObjectNotFound
HEAD     /dav/LocalPass/data.vault  → 409 Conflict
```

`headInfo` / `propfindInfo` / `DownloadVault` 只把 404 当成「首次同步」，409 被当作硬失败，
`UpdateSyncConfig` 于是直接回滚 —— 流程根本没走到 `UploadVault` 的「建目录 + 上传」。

### 修复

- 新增 `missingObject(status)`：404 与 409 都表示「目标还不存在」，统一归为 `ErrRemoteFileNotFound`；
  `headInfo` / `propfindInfo` / `DownloadVault` / `GetUserInfo` / `collectionExists` 全部改用它。
- `statusError` 的 409 文案改为「父目录不存在或路径冲突，程序会自动创建缺失的那一层」。
- 诊断结论修正：409 → 「父目录尚不存在（首次同步会自动创建）」；目录 404 → 「目录尚不存在」，
  不再误导用户去改服务器地址。

### 测试

新增 `TestWebDAV409MeansNotFound`（409 → ErrRemoteFileNotFound → 自动建目录 → 上传成功）、
`TestUpdateSyncConfigCreatesMissingDirOn409`（应用层复现用户诊断报告中的完整链路）。
假服务器与 `davStub` 都新增 `conflictOnMissingParent` 开关复现坚果云行为。
core WebDAV 16 个 + 应用层同步 9 个用例全部通过。

---

## v1.3.5 — 修复坚果云「上传失败（HTTP 404）」（2026-12-01）

- 范围：坚果云 WebDAV 根目录写入路径
- 影响面：`core/provider_webdav.go`、`app.go`（`UpdateSyncConfig`）、`frontend/src/components/SyncView.tsx`
- 数据结构：无变化

### 原因：坚果云的 /dav/ 根目录「可读不可写」

这是服务端行为，不是配置错误。实测与多方印证：

| 请求 | 结果 |
|---|---|
| `PROPFIND https://dav.jianguoyun.com/dav/` | **207**（可读） |
| `PUT https://dav.jianguoyun.com/dav/data.vault` | **404**（不可写，RFC 应回 403/405） |
| `PUT https://dav.jianguoyun.com/dav/任意子目录/x` | **201**（正常） |

同类项目也踩过同一个坑（「配置 /dav 根地址时 PROPFIND 返回 207，但直接 PUT 返回 404；创建
/dav/PaperLoom/ 后同一账号 PUT 返回 201」）。Zotero 等第三方应用的处理方式是同理：自动在根下建
自己的子目录（`zotero/`）。

### 修复

| 改动 | 说明 |
|---|---|
| 自动落到子目录 | 坚果云地址若指向根目录（`/dav/`、`/dav`、仅域名），自动改写到 `/dav/LocalPass/`；用户自己填了子目录则完全尊重 |
| 保存即写回 | `UpdateSyncConfig` 先规范化再落盘，界面显示的地址就是真正生效的地址（不会出现「看着没问题、实际写不进去」） |
| 目录自动创建 | `LocalPass/` 不存在时由 MKCOL 建出来（父目录 `/dav/` 已存在，满足坚果云「父目录必须存在」的要求） |
| 提示更新 | 地址输入框与 403/404 错误提示都写明「根目录可读不可写，文件放在同级 LocalPass/」 |

### 测试

新增 `TestWebDAVReadOnlyRootNormalize`（6 种地址写法）、
`TestWebDAVUploadsIntoContainerWhenRootNotWritable`（根目录 PUT 404 → 自动写进 LocalPass/ → 状态查询看到同一文件）；
假服务器新增 `rootNotWritable` 开关复现坚果云行为。WebDAV 15 个 + 应用层同步 8 个用例全部通过。

---

## v1.3.4 — 修复「云端认证失败（HTTP 403）」（2026-12-01）

- 范围：WebDAV 目录创建逻辑与错误分类
- 影响面：`core/provider_webdav.go`、`app.go`（新增 `DiagnoseSync`）、`frontend/src/components/SyncView.tsx`
- 数据结构：无变化

### 原因（v1.3.3 引入的回归）

`ensureCollection()` 会对 endpoint 的**每一级**路径发 `MKCOL`，包括服务商预置的
WebDAV 根（坚果云的 `/dav/`）。实测坚果云对已存在的根目录执行 `MKCOL` 返回 **403**
（而不是规范建议的 405），而 `authError` 把 403 归为 `ErrRemoteAuth`，于是：

```
PUT /dav/我的坚果云/data.vault → 404（目录不存在）
  → ensureCollection 对 /dav/ 发 MKCOL → 403
  → 被当成认证失败 → 界面显示「云端认证失败（HTTP 403）」
```

用户看到的是「密码不对」，实际问题却是「目录建不出来」，排查方向被完全带偏。
真实凭据错误坚果云返回的是 **401**（已实测：无凭据/错密码/空密码均为 401）。

### 修复

| 改动 | 说明 |
|---|---|
| 先查后建 | `ensureCollection` 对每级目录先发 `Depth:0` 的 `PROPFIND`，只对 404 的层级 `MKCOL`，预置根目录不再被碰 |
| 403 不再等于认证失败 | `authError` 只认 401；403 单独归类为「服务端拒绝」，附可能原因（写权限/限流/路径） |
| 403 不强建目录 | PUT 返回 403 时先 `PROPFIND` 确认目录是否存在：存在就直接报原错误，避免限流时反复 MKCOL |
| 带上服务端说明 | 拒绝响应的前 256 字节会附在错误末尾（坚果云限流时会在 body 里说明） |
| 新增「诊断连接」 | `App.DiagnoseSync` 按 OPTIONS → PROPFIND → HEAD 探测并输出报告，界面错误态可一键查看 |
| 界面分因 | 403 单独一套提示（地址/限流/目录权限），不再走「请改用应用密码」 |

### 测试

新增 5 个用例：`TestWebDAVRootCollectionNeverMKCOL`、`TestWebDAV403IsNotAuthFailure`、
`TestWebDAVUploadCreatesOnlyMissingLevels`、`TestWebDAVProbeSteps`、
`TestUpdateSyncConfigToSubdirUnderPresetRoot`、`TestUpdateSyncConfig403IsNotAuthError`、`TestDiagnoseSyncReport`。
假服务器改为「根目录 MKCOL → 403」，与坚果云一致，避免再次掩盖问题。

---

## v1.3.3 — 修复 WebDAV「上传失败（HTTP 404）」（2026-12-01）

- 范围：WebDAV 目录处理与地址规范化
- 影响面：`core/provider_webdav.go`、`app.go`（`UpdateSyncConfig`）、`frontend/src/components/SyncView.tsx`
- 数据结构：无变化

### 原因

WebDAV **不会自动创建父目录**。用户把服务器地址填成 `https://dav.jianguoyun.com/dav/LocalPass/`
（或误写成 `.../dav/data.vault`、`.../dav//`）时，请求落到不存在的路径上，PUT 直接 404。
更早一步还会被 `GetUserInfo` 的 PROPFIND 挡住，导致连「建目录」的机会都没有。

### 修复

| 改动 | 说明 |
|---|---|
| 自动建目录 | PUT 返回 404/409 时，按 endpoint 逐级 `MKCOL`（已存在返回 405/3xx 视为成功）后重试一次 |
| 容忍缺失目录 | `GetUserInfo` 遇到 404 返回 `ErrRemoteFileNotFound`；`UpdateSyncConfig` 视其为「目录待创建」而不是配置错误 |
| 地址规范化 | 合并重复斜杠、清理 `./..`、误把 `data.vault` 当目录时自动去掉；中文目录按百分号编码 |
| 提示更具体 | 404 提示带上实际写入的完整 URL；401 提示应用密码；403 提示凭据被撤销/无权限 |
| 界面 | 同步卡片错误态新增「重新检测」按钮 |

### 测试

新增 `TestWebDAVUploadCreatesMissingCollection`、`TestWebDAVEndpointPathCleanup`、`TestWebDAVChinesePathEscaped`、
`TestUpdateSyncConfigCreatesSubdirectory`（复现「配置到不存在子目录」→ 自动建目录 → 首次上传 → 再同步成功）。
全部 WebDAV/同步相关用例 14 个通过。

---

## v1.3.2 — 修复 WebDAV 同步「点了没反应」（2026-12-01）

- 范围：WebDAV provider、同步错误处理、保存配置时的连接校验、同步页提示
- 影响面：`core/provider_webdav.go` 重写、`app.go`（`UpdateSyncConfig` / `TriggerManualSync`）、`frontend/src/components/SyncView.tsx`
- 数据结构：**无变化**

### 问题

界面只显示「未能读取云端文件，可能还未完成首次上传，或配置已失效」，点「立即同步」也没有可读反馈。逐项排查后是四个问题叠加：

| # | 问题 | 后果 |
|---|---|---|
| 1 | 「保存并连接」只写配置，**从不连接、也不做首次上传** | 云端根本没有 `data.vault`，状态永远读不到 |
| 2 | `GetFileInfo` 用 HEAD，且除 404 外**忽略所有状态码** | 401/405 被当成「0.00 KB 成功」；不支持 HEAD 的服务器永远读不到大小 |
| 3 | `TriggerManualSync` 的下载/上传失败**只 `fmt.Printf` 进日志**，函数返回 nil | 界面显示「同步完成」，用户完全不知道失败原因 |
| 4 | `GetUserInfo` 不发请求，直接返回用户名 | 凭据填错（坚果云用登录密码而非应用密码）也显示「已连接」 |

另外：下载失败的 provider 仍会被推送本机库 —— 网络抖动时会**用空库/旧库覆盖云端**。

### 修复

- **保存即验证**：`UpdateSyncConfig` 保存后立刻 `PROPFIND` 校验凭据，失败返回可读错误并**回滚配置**（不会留下一条永远连不上的「已配置」）；云端没有库文件时顺手完成首次上传。
- **状态码语义化**：新增 `ErrRemoteAuth`（401/403 → 提示用坚果云「应用密码」）与 `ErrRemoteFileNotFound`（首次使用，不是故障）；HEAD 返回 405/501 或没有 `Content-Length` 时**自动回退 PROPFIND** 解析 `getcontentlength` / `getlastmodified`。
- **错误不再吞掉**：`TriggerManualSync` 汇总各 provider 的下载/上传错误并返回，界面 toast 直接显示原因（如 `webdav 上传失败：云端认证失败（HTTP 401）…`）。
- **防覆盖**：下载失败的 provider 本轮**跳过推送**，避免用本机库覆盖云端。
- **地址容错**：缺 `https://` 自动补；坚果云只填 `dav.jianguoyun.com` 时自动补 `/dav/`。
- **界面分因提示**：未读到文件时区分「云端还没有备份（点立即同步创建）」/「认证失败（去生成应用密码）」/「其它错误（显示原始原因）」。

### 测试

- `core/provider_webdav_test.go`（假 WebDAV 服务器）：文件不存在、上传后可读、HEAD 405 回退 PROPFIND、认证失败可判别、地址规范化。
- `sync_flow_test.go`：保存时首次上传、错误凭据被拒且回滚、双端拉取-合并-推送、下载失败不覆盖云端。

### 已知限制（本次未改，需产品决策）

多端同步要求各设备的密码库**派生盐一致**（盐存在库文件头里）。新设备用同一主密码新建库会生成不同随机盐，
因而无法解密云端数据。目前可行的做法是**先复制 `vault.dat` 到新设备**再配置同步；
彻底解决需要「从云端恢复」流程（用云端文件头的盐 + 主密码重派生密钥后导入）。

---

## v1.3.1 — 修复登录/注册不拦截保存（2026-12-01）

- 范围：浏览器扩展的「保存密码」捕获链路（`browser-extension/content_script.js`、`background.js`）
- 影响面：扩展 1.0.0 → 1.1.0；桌面端 `appVersion` 1.3.0 → 1.3.1（仅版本号，重新导出扩展即包含新脚本）
- 数据结构：**无变化**

### 问题

坚果云（jianguoyun.com）的登录与注册页都是**服务端 POST 表单**（`/d/login`、`/d/signup`）。
旧实现只在 `document` 上挂 `submit`，并在弹窗之前先异步请求桌面端 `FETCH_PASSWORDS`：

1. 结果回来时页面已开始卸载 → 确认框永远没机会显示，表现为「完全没拦截」；
2. 注册是多步流程（下一步 → 手机验证码 → 完成注册），只挂 `submit` 覆盖不全；
3. 桌面端锁定/未启动时静默失败，用户看不到任何提示；
4. `background.js` 的 `/api/save` 不看 HTTP 状态码，500 也上报 `success: true`。

### 修复

| 改动 | 说明 |
|---|---|
| 四路捕获 | `submit`（捕获阶段）、点击「登录/注册/下一步」类按钮、密码框回车、密码框 change；外加 `pagehide`/`beforeunload` 兜底 |
| 跨页暂存 | 捕获即写 `sessionStorage`（`lp_pending_save_v1`，10 分钟有效），POST 跳转后在目标页读取并弹确认 |
| 原地提示 | 页面没跳走（AJAX 登录）→ 600ms 后原地弹窗；已跳走则让目标页处理，避免双弹 |
| 验证码不误弹 | 表单内 `type=submit` 按钮点击只静默暂存，提示交给 `submit` 事件，图形验证码阶段不会提前弹「保存」 |
| 账号框识别 | 取密码框之前最近的可见文本输入，不依赖 `<form>` 结构（覆盖 div 拼的登录框） |
| 更新而非重复 | 同站点同账号已存在且密码不同 → 弹「更新密码」；密码一致 → 提示已保存并跳过 |
| 失败可见 | 桌面端未连接/已锁定 → 明确 toast，并保留暂存供下次进入重试 |
| 去重 | 3 秒内同凭据只处理一次（点击 + submit 双触发）；已拒绝的凭据本会话不再打扰 |
| 自动填充标记 | 填充字段打 `data-lp-filled`，用户自己改动后清除 → 不再提示保存扩展填的凭据 |
| 请求超时 | `background.js` 统一 4s 超时；`FETCH_PASSWORDS` 区分 401（已锁定）与未运行；`SAVE_PASSWORD` 非 2xx 明确报错并进加密离线队列 |

### 测试

新增 `test/extension/`（Playwright + 真实 Chromium，桩替换 `chrome.*`）：

- POST 表单登录跳转后仍弹保存框；
- 无 `<form>` 的 AJAX 登录原地弹框；
- 注册页（账号 + 密码 + 确认密码）取对字段；
- 自动填充过的凭据不再重复提示；
- 验证码流程只弹一次。

本地运行：`cd test/extension && npm i playwright-core && node run-test.js`（9/9 通过）。

---

## v1.3.0 — 后台服务模式（2026-12-01）

- 范围：新增无窗口服务模式、GUI 关窗驻留、开机自启、本地服务健壮性
- 影响面：`main.go`、`app.go`、`service.go`(新)、`autostart.go`(新)、`process_*.go`(新)、`core/server.go`、`core/config.go`、`frontend` 设置页
- 数据结构：**无变化**；`config.json` 新增三个可选字段（`keepInBackground` / `autoStart` / `serviceAddr`），旧版本读取时忽略

### 新增

| 能力 | 用法 | 说明 |
|---|---|---|
| 服务模式 | `LocalPass --service` | 不创建窗口、不加载 WebView，仅跑本地 HTTP API；实测常驻 RSS ≈40MB（界面进程 150MB+） |
| 服务模式解锁 | `--keyring`(默认) / `--ask-password` / `--password-stdin` / `LOCALPASS_PASSWORD` | 钥匙串优先；密码输入不回显；`--remember` 可把密钥写回钥匙串 |
| 周期同步 | `--sync-every 15m`（默认 15m，`0` 关闭） | 未配置 provider 时自动跳过，不联网 |
| 空闲锁库 | `--idle-lock 30m`（默认关闭） | 空闲超时清空内存密钥，扩展转 401，`--status` 显示「已锁定」 |
| 管理命令 | `--status` / `--stop` | 健康检查走 `/api/status`；停止发 SIGTERM 并等待进程退出 |
| 关窗驻留 | 默认开启，设置页可关 | 关窗即最小化，本地服务不断；`beforeClose` 在已解锁且开启驻留时阻止退出 |
| 静默退出 | 菜单「退出 LocalPass」/ 设置页「退出应用」 | `QuitApp` 先置 `quitting` 再 `runtime.Quit`，不被驻留逻辑拦下 |
| 开机自启 | 设置页开关 | macOS LaunchAgent `cn.localpass.agent`、Windows `HKCU\...\Run`、Linux `~/.config/autostart`，一律以 `--service` 启动 |
| 设置页「后台服务」卡片 | 设置 → 后台服务 | 监听状态 / 运行时长 / 累计请求 / 独立服务进程 pid / 复制启动命令 |

### 修复与加固

- `core/server.go` 重写启动流程：先 `net.Listen` 再 `Serve`，端口占用返回错误而不是 `panic`；`Start/Stop` 幂等且并发安全（此前多次解锁会重复绑定 4848）。
- HTTP 服务补齐 `ReadHeaderTimeout` / `ReadTimeout` / `WriteTimeout` / `IdleTimeout` / `MaxHeaderBytes`；响应统一 `Cache-Control: no-store` 与 `X-Content-Type-Options: nosniff`。
- 新增 `/api/status`（`ok/unlocked/addr/uptime/requests`），不泄露任何条目内容。
- `main.go` 自实现参数解析：忽略 macOS Finder 注入的 `-psn_*` 与未知参数（此前用 `flag` 会直接启动失败）。
- 解锁后与空闲时调用 `debug.FreeOSMemory()`，把 Argon2id 的 64MB 临时内存归还系统。
- 前端自动锁定在窗口最小化（后台驻留）期间暂停计时，避免「一关窗扩展就失效」。

### 验证

- `go vet . ./core`、`go test . ./core`、`npx tsc --noEmit`、`npm run build`、`wails build` 全部通过。
- 服务模式端到端：临时 HOME 造库 → `--service --password-stdin` 启动 → `/api/passwords`、`/api/save`、`/api/status` 正常 → `--idle-lock 5s` 后请求转 401 → `--status` 显示已锁定 → `--stop` 优雅退出。

---

## v1.2.2 — UI 2.0（2026-11-30）

- 版本：v1.2.2（UI 2.0 + 详情栏增强 + 排版可读性 + 外部写入实时刷新）
- 日期：2026-11-30（初版 2026-11-26）
- 范围：桌面端界面全面重构、应用图标、中栏可调宽、站点图标自动获取、详情栏可收起与信息扩充
- 影响面：`frontend/src` 全部视图层 + 新增 `core/favicon.go` + 应用图标资源
- 数据结构：**无变化**，`vault.dat` 格式与既有条目不受影响

> 说明：当前工作区还并存其它未提交批次（存储层 `envelope/store/history/identity` 重构、云同步 provider 移除、浏览器扩展改动），本文只覆盖 UI 相关的这一轮，不涉及上述内容。
>
> v1.2.0 的增量见文末第 10 节。

---

## 1. 一句话摘要

把原「深色玻璃拟态 + 卡片平铺 + 8 项平铺导航 + 大量内联样式 + emoji 图标」的界面，换成一套**浅色优先、语义令牌驱动、三栏主从（238 / 可调 348 / ≥440）**的桌面级界面，并补上三件一直被用户抱怨的事：**能认出是哪个网站的图标**、**中栏能自己拉宽**、**应用有了正式图标**。

---

## 2. 用户可感知的变化

| 维度 | 之前 | 现在 |
|---|---|---|
| 主题 | 强制深色，玻璃拟态 | 默认浅色，深色对等；用户切换后记住（`lp-theme`） |
| 结构 | 侧栏 + 卡片网格列表 + 居中弹窗详情 | 侧栏 + 列表 + 常驻详情三栏，新建/编辑走右侧 430px 抽屉 |
| 导航 | 8 项平铺（密码/收藏/回收站/同步/导入/体检/扩展/日志/设置） | 三组：密码库 / 分类 / 工具；同步状态与设置收进页脚 |
| 条目图标 | 首字母彩色块 | 自动取站点真实 favicon，取不到才回退首字母 |
| 中栏宽度 | 固定 | 可拖拽 268–620，双击复位，方向键微调，宽度记忆 |
| 排序 | 按钮只弹提示（假的） | 真实切换「最近修改 / 名称」，状态可见 |
| 列表副标题 | 「登录 · 域名」，银行卡会显示「09」 | 「账号 · 域名」；非登录型才显示类型标签 |
| 安全体检 | 纯列表 | 评分卡（score/100 + 进度条 + 弱密码/重复使用/未开 2FA 计数） |
| 弱密码标记 | 安全笔记、银行卡也被标黄 | 仅登录型条目参与判定 |
| TOTP 环 | 方向与剩余时间相反 | 弧长即剩余时间，≤5 秒转警示色 |
| 操作日志 | 英文类型/状态、时间宽度漂移 | 中文类型与状态、固定 `YYYY-MM-DD HH:mm:ss` |
| 应用图标 | 占位图 | 蓝底白盾 + 挖空锁孔，含 Windows 七尺寸 ICO |

---

## 3. 设计体系

### 3.1 令牌

`frontend/src/styles/theme.css`（788 行）集中定义，组件只消费语义令牌、不写死颜色：

| 组 | 令牌 | 取值 |
|---|---|---|
| 背景/面 | `--bg` `--sidebar` `--surface` `--surface-2/3` | `#f4f6fa` / `#f7f8fb` / `#fff` / `#f5f7fa` / `#eaeef4` |
| 描边 | `--border` `--border-2` | `#e4e8ef` / `#d2d9e3` |
| 文字 | `--text` `--text-2` `--text-3` | `#101319` / `#59616f` / `#626d7c` |
| 强调 | `--accent` `--accent-2` `--accent-soft` `--accent-line` | `#2563eb` / `#1d4ed8` / `#edf3ff` / `#c9dcff` |
| 语义 | `--success` `--warning` `--danger`（各带 soft） | `#0f7b55` / `#9a5b08` / `#c92a2a` |
| 圆角 | `--r-sm/md/lg/xl` | 8 / 10 / 12 / 16 |
| 动效 | `--dur-fast/base/slow` `--ease-out` | 140 / 200 / 300ms，`cubic-bezier(.16,1,.3,1)` |
| 字体 | `--font` `--mono` | 系统栈（SF Pro Text / PingFang SC）+ SF Mono |

- 深色不是另写一套色值，而是覆盖同名语义变量，因此新增组件无需双份样式。
- 保留旧变量别名（`--bg-primary`、`--accent-color`、`--glass-*` 等）映射到新令牌，避免残留局部样式失效。
- `--text-3` 由 `#737d8c` 调深到 `#626d7c`：在白底与 `#f4f6fa` 上均 ≥ 4.5:1，满足 WCAG AA 小字。

### 3.2 布局

```css
.app { grid-template-columns: 238px var(--list-w, 348px) minmax(440px, 1fr); }
```

| 断点 | 侧栏 | 中栏 | 详情 |
|---|---|---|---|
| > 1180 | 238 | 348（可调） | ≥ 440 |
| ≤ 1180 | 216 | 310（可调） | ≥ 380 |
| ≤ 960 | 190 | 272（可调） | ≥ 300，整体 `min-width: 780px` |

宽屏下不再隐藏详情栏；不再依赖 JS 测量来计算宽度。

---

## 4. 组件层

### 4.1 新增（前端 2 471 行 TSX + 788 行 CSS）

| 文件 | 行数 | 职责 |
|---|---|---|
| `styles/theme.css` | 788 | 令牌 + 全部组件样式（含断点、`prefers-reduced-motion`） |
| `components/ui.tsx` | 289 | Toast / Dialog / Switch / Avatar / `pwScore` / `hasLoginPassword` / `isWeakPassword` |
| `components/icons.tsx` | 227 | 内联 SVG 图标集，替换全部 emoji |
| `components/LibraryView.tsx` | 479 | 列表：搜索、chips 筛选、排序、选中态、空态 |
| `components/ItemDrawer.tsx` | 518 | 新建/编辑抽屉（430px，含类型切换与字段校验） |
| `components/ItemDetail.tsx` | 259 | 详情栏：字段复制、密码显隐、告警、操作区 |
| `components/Sidebar.tsx` | 155 | 三组导航 + 页脚（同步状态／设置） |
| `components/Favicon.tsx` | 135 | 站点图标取用、回退、开关联动 |
| `components/HistoryBits.tsx` | 132 | 修改历史与回收站片段 |
| `components/PaneResizer.tsx` | 127 | 中栏拖拽手柄 |
| `components/TOTPDisplay.tsx` | 84 | 重写：倒计时环 + 复制 |
| `components/BrandMark.tsx` | 66 | 应用内品牌标识（与图标同几何） |

### 4.2 删除（8 个文件）

`PasswordsView.tsx`（782 行）、`PasswordsView.css`、`FavoritesView.tsx`、`App.css`、`style.css`、`SettingsView.css`、`SyncView.css`、`ImportView.css`。

原先「收藏 / 回收站」是独立视图，现改为列表内的 chips 筛选，减少导航层级与重复列表实现。

### 4.3 修改

`App.tsx`（主题与宽度状态、快捷键、主从编排）、`main.tsx`（引入 `theme.css`）、`SettingsView.tsx`、`SyncView.tsx`、`ImportView.tsx`、`ExtensionView.tsx`、`AuditLogView.tsx`（统一到新组件与令牌）。

前端整体：**19 个文件，+1 550 / −2 842 行**（净减 1 292 行，主要来自合并重复视图与清掉内联样式）。

---

## 5. 新增能力

### 5.1 中栏可调宽（`PaneResizer`）

- 范围 268–620，上限再按视口收敛（侧栏宽 + 详情栏最小 320）。
- 拖动期间直接写 CSS 变量 `--list-w`，不走 React state，避免每帧重渲染；松手 `onCommit` 写入 `localStorage['lp-list-w']`。
- 双击复位 348；`←/→` ±8，`Shift` ±48，`Home/End` 到极值；`Enter/Space` 复位。
- 悬停只显示 4×30 抓手，拖动才出现 2px accent 竖线与 `N px` 徽标；`body.resizing` 期间锁定 `col-resize` 与文本选中。
- `role="separator"` + `aria-orientation` + 键盘可达；`setPointerCapture` 以 try/catch 兜底（合成事件会抛错）。

### 5.2 站点图标自动获取

**Go 端** `core/favicon.go`（495 行，另有 133 行单测）：

- 按**主机名**取图，只直连目标站点，不经 Google/DDG 等第三方图标服务——访问了哪些站点本身就是敏感信息。
- 解析顺序：首页 `<link rel="icon">` 中尺寸最大者 → `/apple-touch-icon.png` → `/apple-touch-icon-precomposed.png` → `/favicon.ico`。
- ICO 手工解析：多帧取最大；内嵌 PNG 直取；BMP 帧解 24/32 位后转 PNG（WKWebView 对 `image/x-icon` 支持不稳）。返回 data URI。
- 缓存：`~/.localpass/favicons/<sha1>.txt`，成功 30 天、失败 1 天；进程内 6 小时。
- 限流与预算：并发 6 个槽、单站总预算 10 秒、单图上限 512KB。
- 新增绑定：`GetFavicon(url) string`、`ClearFaviconCache()`。重新生成 Wails 模块时顺带修正了 `ExportCSV`、`GetDeletedItems`、`GetItemHistory` 的陈旧签名。

**前端** `components/Favicon.tsx`：

- 替换列表 30px 与详情 44px 的首字母色块；无网址、取不到、`onError` 一律回退首字母。
- 模块级 memo 只缓存成功结果（空值可能只是排队超时，不该长期记住）。
- `siteHost()` 做形态校验，避免把银行卡有效期「09/28」当成域名。
- 设置页「安全与隐私 → 站点图标」：开关（`lp-favicon`，默认开）+ 清除缓存；变更经 `lp-favicon-change` 事件通知所有图标重算。

### 5.3 应用图标

- 主稿 `design/icon.svg`：1024 画板，squircle 944×944 @ (40,40)，圆角 224；底板渐变 `#4C81F8 → #2563EB → #0F2A70`；白色盾牌 216–808 × 170–892，肩圆角 104；锁孔用 mask 挖空、透出底板渐变。
- 栅格化 `design/icon-1024.png`（Chrome headless，`--default-background-color=00000000` 保透明）→ 覆盖 `build/appicon.png`（Wails 据此生成 icns）。
- `build/windows/icon.ico`：16/24/32/48/64/128/256 七尺寸，手工拼 ICONDIR + PNG 负载（72 558 字节）。
- 应用内 `BrandMark.tsx` 用同一几何绘制，`useId` 生成渐变 id 防止多实例冲突。

---

## 6. 兼容性

| 项 | 说明 |
|---|---|
| 数据结构 | 无改动，既有 vault 可直接打开 |
| 新 localStorage 键 | `lp-theme`、`lp-list-w`、`lp-favicon`；缺失时均有默认值（浅色 / 348 / 开） |
| 新磁盘目录 | `~/.localpass/favicons/`（可随时删除，仅影响首屏加载速度） |
| 主题行为变更 | 首次启动**固定浅色**，不再跟随系统深色；如需恢复跟随，需另做「跟随系统」选项 |
| 网络行为 | 首次见到新站点会发起最多 4 次 HTTP 请求（≤10s）；离线或超时则静默回退首字母 |
| 隐私 | 图标请求只发往条目自身域名，不经过第三方 |

---

## 7. 验证记录（2026-11-26 复跑）

| 项目 | 结果 |
|---|---|
| `cd frontend && npx tsc --noEmit` | 通过，无输出 |
| `npm run build` | 通过（产物用于静态截图） |
| `go build -o /dev/null .` | 通过 |
| `go test ./core/ -run "Favicon\|Icon"` | `ok localpass/core 0.681s` |
| 界面核对 | 构建产物 + 注入 mock `window.go`，无头 Chrome 截图 1440 / 1180 / 920 三宽度，覆盖浅色、深色、锁屏、抽屉、设置页 |
| 图标探针 | github / figma / notion / cmbchina / bilibili 均取到真实图标；google 因网络不可达，10s 超时后回退首字母 |

> `go build ./...` 会在 `scratch/testzip.go` 报未使用的 import 而失败。该目录是临时草稿，不属于产品代码，建议提交前删除或加入 `.gitignore`。

---

## 8. 已知限制

1. **未跑 `wails dev` 真机**：拖拽手感、WebKit 下字体回退与 `stroke-dasharray` 过渡、Dock/任务栏图标刷新，均待真机确认。
2. **favicon 缓存只按时间过期**，没有总量上限与 LRU 淘汰；长期使用可能累积数万个小文件（已列为待办）。
3. 暗色图标 / 单色 SVG 图标按位图直接使用，未做主题适配。
4. 超时站点每次冷启动会重试一次（失败缓存仅 1 天），弱网下首屏偶有 10s 级延迟。
5. 暂不支持用户手动上传/指定条目图标。
6. 未做「跟随系统主题」选项。

---

## 9. 建议的下一步

- 真机验收：`wails dev` 跑一遍拖拽、快捷键、抽屉、TOTP、深色切换，重点看 WebKit 细节。
- 给 favicon 缓存加容量上限（如 2 000 个 / 64MB，超出按最久未用淘汰）。
- 把图标规范补进 `design/design-spec.html`，与令牌表并列，便于后续换肤。
- 验证导入/导出、回收站、修改历史三条链路（本轮重新生成了 Wails 绑定）。

---

## 附：涉及文件清单

**新增**

```
frontend/src/styles/theme.css
frontend/src/components/{icons,ui,Sidebar,LibraryView,ItemDetail,ItemDrawer,
                          TOTPDisplay,HistoryBits,BrandMark,Favicon,PaneResizer}.tsx
core/favicon.go  core/favicon_test.go
design/{prototype.html,design-spec.html,icon.svg,icon-1024.png,icon-sheet.html}
build/appicon.png  build/windows/icon.ico
```

**修改**

```
frontend/src/App.tsx  frontend/src/main.tsx
frontend/src/components/{SettingsView,SyncView,ImportView,ExtensionView,AuditLogView}.tsx
frontend/wailsjs/go/{main/App.d.ts,main/App.js,models.ts}
app.go
```

**删除**

```
frontend/src/components/PasswordsView.tsx
frontend/src/components/PasswordsView.css
frontend/src/components/FavoritesView.tsx
frontend/src/components/{App,SettingsView,SyncView,ImportView}.css
frontend/src/style.css
```

---

## 10. v1.2.0 增量：详情栏可收起 + 更多信息（2026-11-27）

### 10.1 详情栏可收起 / 展开

- 列表页头部新增面板开关（`panelRight` / `panelRightClose`），详情栏头部右上角也有「收起详情栏」按钮；快捷键 **⌘I**（仅密码库视图生效）。
- 收起后栅格由三栏变两栏（`238 / minmax(0,1fr)`，断点同步为 216、190），列表占满剩余宽度；列表内容居中限制在 **780px**，避免行被拉成超长条；原分栏拖拽把手自动隐藏。
- 状态持久化到 `localStorage['lp-detail-open']`（`1/0`，默认展开）。
- 收起状态下点选条目会自动展开详情——点条目通常意味着想读它；仅用 ↑↓ 键移动选择时不会强行展开。
- 可访问性：开关带 `aria-pressed`，收起按钮带 `aria-label`，与既有键盘操作一致。

### 10.2 详情栏新增信息

| 区块 | 内容 |
|---|---|
| 安全评估（仅登录型） | 密码强度 4 段条（弱/一般/良好/强）、是否重复使用（含共用条目数）、双重验证状态、上次改密时间（取 `fieldTs.password`） |
| 历史版本（非回收站） | 时间线：版本号、相对时间、改动字段摘要、来源（界面/扩展/导入/同步/回滚…）；点开可预览该版本完整内容（敏感值默认打码，可切换显示），非当前版本提供「恢复到此版本」；分页「查看更早的 N 个版本」 |
| 同一站点（最多 5 条） | 同域名下的其它条目，点击直接切换选中 |
| 元信息 | 创建时间、最近修改、当前版本、条目 ID（前 8 位，可复制） |

- 历史 diff 中的密码 / TOTP 一律走 `maskValue` 打码，不在界面回显明文。
- 备注区块从「登录型分支」中提出来，银行卡、通行密钥等类型也能显示备注。
- 恢复到旧版本会生成一个新版本，历史不被改写；操作前有确认弹窗，文案明确这一点。

### 10.3 涉及文件

- `components/ItemDetail.tsx` — 重写，新增安全评估 / 历史版本 / 同一站点 / 元信息，头部加收起按钮。
- `components/LibraryView.tsx` — 新增 `detailOpen` 状态与开关按钮、同站点条目计算、恢复版本确认弹窗。
- `App.tsx` — 详情栏开合状态持久化、`⌘I` 快捷键、`no-detail` 布局类。
- `components/icons.tsx` — 新增 `panelRight`、`panelRightClose`、`chevronRight`、`undo`、`link`。
- `styles/theme.css` — 收起态栅格与居中规则、`.vlist/.vitem/.vhead` 版本时间线、`.metric/.pw-bar` 安全评估、`.rel-item` 同站点列表、吸顶详情头。

### 10.4 验证

- `npx tsc --noEmit` 通过；`npm run build` 通过。
- 构建产物 + mock 数据无头渲染，逐项核对：默认（1440）、历史展开（1280/1440）、窄窗（920）、深色（1280）、滚动后吸顶头部、银行卡详情、收起态。
- 未跑 `wails dev` 真机：吸顶与拖拽联动、WebKit 下 `position: sticky` 与 `⌘I` 的实际手感待确认。

### 10.5 待办

- 历史版本目前按需请求（每次切换条目一次 IPC），条目很多时可加会话级缓存。
- 可考虑把「安全评估」与列表的弱密码 / 重复使用判定共用一个 hook，避免两处阈值漂移。

### 10.6 排版可读性调整（2026-11-30）

**反馈**：字整体看着不够清晰。

**根因（四项叠加）**

1. `body` 上写了 `-webkit-font-smoothing: antialiased`。这会在 WebKit 里关掉次像素渲染，中文小字笔画变细发虚；1x 屏上尤其明显。
2. 字号重心偏低：`.section-label` / `.form-hint` / `.meta-row` / `.vmeta` 等 19 处为 10.5px，12 处 11px——中文在这个尺寸下笔画粘连。
3. 次级文字用 `--text-3`，部分再叠 `opacity: .8`，实际对比度掉到约 3.3:1（低于 AA 4.5:1）。
4. `<html lang="en">`，CJK 走非 SC 的字形回退，字形与标点都不是简中标准形态。

**处理**

| 项 | 前 | 后 |
|---|---|---|
| 字体平滑 | `-webkit-font-smoothing: antialiased` | 移除，恢复系统默认（保留 `-webkit-text-size-adjust: 100%`） |
| 字号阶梯 | 9.5 / 10 / 10.5 / 11 / 11.5 / 12 / 12.5 / 13.5 | 10.5→11、11→11.5、11.5→12、12→12.5、12.5→13、13.5→14、16.5→17（91 处声明统一换算，最小可视字号落在 11px） |
| 浅色 `--text-2` | `#59616f` | `#4d5665`（白底 7.41:1） |
| 浅色 `--text-3` | `#626d7c` | `#5b6573`（白底 5.91:1，`#f4f6fa` 5.46:1） |
| 深色 `--text-2` | `#a2acbb` | `#b3bdca`（`#161b23` 9.09:1） |
| 深色 `--text-3` | `#818b9b` | `#8f99a9`（6.01:1，surface-2 5.55:1） |
| 文档语言 | `lang="en"` | `lang="zh-CN"`（窗口标题一并改为 `LocalPass`） |
| 区块标签字距 | `.08em` | `.04em`（11px 中文不需要那么松） |
| 空状态说明 | `opacity: .8` | 去掉透明度，直接用 `--text-3` |

同步调整了 4 处内联字号（扩展页、导入页、历史快照标题、列表空态说明）。

**验证**：`tsc --noEmit` 与 `npm run build` 通过；在 1440 / 1180 / 920 三个宽度、浅色与深色、解锁页、设置页、操作日志表格、新建抽屉逐屏核对，未出现截断、换行错位或挤压。行高与栅格未改动，宽度仍为自适应。

**说明**：Retina 屏上移除 `antialiased` 的视觉收益有限，主要收益来自字号与对比度；1x 外接屏收益最明显。真机（WKWebView）观感仍建议启动后确认一次。

## 11. v1.2.2 增量：浏览器扩展写入后即时刷新（2026-11-30）

### 11.1 问题

用浏览器扩展新增密码或通行密钥后，桌面端列表不更新，必须退出重开才能看到。原因是写入链路全程没有任何「数据已变」的通知：

- 扩展 → `POST 127.0.0.1:4848/api/save` → `App.addPasswordFromExtension` → `saveAndSyncLocked` 落盘，之后流程结束。
- 前端只在自身操作（新建、编辑、删除、导入、手动同步）后主动 `load()`，`dataVersion` 也只在解锁与手动同步时自增。
- 全程没有 `EventsEmit`（`grep` 结果为 0 处），前端无从得知后台已经写入了新数据。

### 11.2 处理

后端 `app.go`：

- 新增 `notifyVaultChanged(reason string)`，向 Wails 前端广播事件 **`vault:changed`**，载荷 `{reason, at}`。用 goroutine 发送并 `recover()` 兜底，因为调用点可能处于持锁状态（`saveAndSyncLocked`），且窗口关闭时不应 panic。
- 在 `saveAndSyncLocked()` 落盘成功后调用（`reason: "write"`）。这是所有写路径的唯一收口，扩展新增/合并、界面新增/编辑、删除、恢复、导入全部覆盖。
- 在 `TriggerManualSync()` 合并远端并落盘成功后调用（`reason: "sync"`），云端拉下来的条目也会即时出现。

前端：

- `App.tsx` 订阅 `vault:changed`，**220ms 去抖**后 `setDataVersion(v+1)`。去抖是因为一次扩展写入会连带触发后台上传，同步完成时还会再发一次事件，两次合并成一次重载。
- 增加**窗口 focus 兜底**：WebView 在窗口隐藏时可能延迟派发事件，回到应用时补一次刷新；2 秒内刚刷过则跳过，避免来回切窗口反复重载。
- `LibraryView` 的 `load()` 加请求序号守卫，只接受最后一次请求的结果，避免「旧请求后到覆盖新数据」的乱序（并发触发重载后这个竞态才变得现实）。

### 11.3 行为说明

- 刷新是静默的：不弹提示、不改选中项、不关抽屉。新条目出现在列表里，当前选中保持不动。
- 界面自身的写操作也会收到该事件，会多一次本地 IPC 重载；代价可忽略，换来的是不必区分来源、少一处漏发风险。

### 11.4 验证

- `go build` / `go vet` / `tsc --noEmit` / `npm run build` 均通过。
- 用构建产物 + mock 后端做端到端验证：桩化 `window.runtime.EventsOnMultiple`，在 2.2s 时向数据里插入一条「Linear（扩展保存）」并派发 `vault:changed`。截图确认列表首行出现该条目、左侧「全部项目」计数由 9 变为 10，且详情栏仍停留在原选中项。

### 11.5 待办

- 事件载荷目前只带 `reason` 与时间戳，未带变更摘要；若将来要做「扩展已保存 N 条」类提示，需要在后端补条目 ID 列表。
- 未在 `wails dev` 真机验证 WebView 在窗口隐藏状态下的事件派发时机，focus 兜底即为该场景的准备。
