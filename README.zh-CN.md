# 🔐 LocalPass

[English](README.md) · **简体中文**

本地优先的跨平台密码管理器，自带浏览器自动填充扩展。

所有凭据以 **Argon2id（128 MiB）+ AES-256-GCM** 加密后只存在本机，云端仅同步密文，主密码永不上传。

![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)
![Wails](https://img.shields.io/badge/Wails-v2.13-f94877)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=white)
![TypeScript](https://img.shields.io/badge/TypeScript-5.6-3178C6?logo=typescript&logoColor=white)
![Vite](https://img.shields.io/badge/Vite-7-646CFF?logo=vite&logoColor=white)
![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows-lightgrey)
[![ci](https://github.com/LeeMoon-glow/localpass/actions/workflows/ci.yml/badge.svg)](https://github.com/LeeMoon-glow/localpass/actions/workflows/ci.yml)
[![release](https://github.com/LeeMoon-glow/localpass/actions/workflows/release.yml/badge.svg)](https://github.com/LeeMoon-glow/localpass/actions/workflows/release.yml)

当前版本：**2.3.0**

---

## 📸 界面预览

**解锁页** — 主密码 / Touch ID / 恢复码三选一，数据只在本地解密

![解锁页](docs/screenshots/unlock.png)

**主界面** — 左侧分类导航，中间条目列表，右侧详情：登录信息、TOTP（带倒计时）、安全评估、历史版本、备注与同站点重复条目提示

![主界面](docs/screenshots/main.png)

**编辑界面** — 侧滑抽屉，按类型切换（登录 / 通行密钥 / 安全笔记 / 银行卡），密码强度条与 TOTP 二维码实时预览

![编辑界面](docs/screenshots/edit.png)

**安全体检** — 弱密码、重复使用、未开 2FA 的数量与评分，点击可定位到具体条目

![安全体检](docs/screenshots/health.png)

**浏览器插件** — 配对令牌只展示掩码，扩展通过本机回环端口取密码；页面给出提取、加载、诊断三步

![浏览器插件](docs/screenshots/extension.png)

**设置** — 密码库位置与大小、后台服务监听状态与请求数、关窗驻留、开机自启、主密码与恢复码

![设置](docs/screenshots/settings.png)

---

## ✨ 功能

**安全与加密**

- 信封加密（格式 `hv=2`）：主密码只包裹随机 DEK，改主密码不必重写整库；支持恢复码
- 双因素解锁：主密码 / Touch ID（macOS LocalAuthentication）
- 自动锁定、剪贴板超时清空、密码库目录迁移、审计日志（最近 1000 条）
- 密码库文件权限 `0600`，落盘目录 `0700`

**密码管理**

- 条目增删改查、收藏、标签、修改历史（可回滚旧版本）、安全笔记、信用卡
- 回收站：软删除、恢复、彻底删除（带墓碑标记，避免被云端旧副本「复活」）
- TOTP 2FA：6 位动态码，支持二维码图片扫码录入
- Passkey：软件级 WebAuthn（ECDSA P-256，attestation `none`），支持网站注册与登录

**浏览器扩展（Manifest V3）**

- 自动填充（含 iframe 内表单）、保存前确认、同账号去重
- 保存确认框：停靠右上角、**10 秒倒计时**后自动收起、多个按产生顺序向下排列；不压暗页面、不阻断页面操作
- 没点确认也不会丢：工具栏角标显示绿色 `1`，弹窗内「保存到 LocalPass」可从登录暂存补存
- 通行密钥拦截：创建 / 使用 / 转交系统三种确认框，按钮文案与场景一致
- 离线加密队列（桌面端未运行或锁定时暂存，1 分钟一次自动补写）
- 内置诊断：一条命令输出「内容脚本是否注入 / 各框架密码框数量 / 捕获与暂存状态 / 桌面端连通性 / 该站点条目数」

**同步与迁移**

- WebDAV 多端「拉取 → 合并 → 推送」，时间戳 + 墓碑冲突合并，重复 ID 自动收敛
- 导入：Chrome / Edge / Firefox / Bitwarden / 1Password 的 CSV，以及 ZIP / 7z 加密压缩包
- 导出：标准 CSV；浏览器扩展可一键「提取并打开插件目录」

**更新**

- 启动后台检查 GitHub Releases（延迟约 8 秒执行一次），发现新版本会提醒：界面 toast、设置入口上的小圆点，以及 macOS / Windows 系统通知
- 设置 → 软件更新 显示当前/最新版本、发布时间与发布说明；「下载并安装」会按平台取安装包、用同一次发布里的 `SHA256SUMS` 校验，然后打开它——是否安装仍由你决定
- 只访问 `api.github.com`，不携带设备标识，也不做任何统计；设 `LOCALPASS_NO_UPDATE_CHECK=1` 可彻底关闭

**运行方式**

- 界面模式 / **后台服务模式**（无窗口，不加载 WebView，常驻约 40 MB）
- 关窗驻留（macOS Dock / Windows 任务栏），菜单与设置页均可真正退出
- 系统托盘常驻：菜单栏/通知区入口，提供「显示主窗口 / 锁定密码库 / 退出」，图标复用应用图标
- 开机自启（macOS LaunchAgent / Windows 启动项）、周期同步

---

## 🛠 技术栈

| 层 | 技术 |
|---|---|
| 桌面框架 | [Wails v2.13](https://wails.io)（Go 1.25 + 系统 WebView） |
| 后端 | Go：Argon2id、AES-GCM、gowebdav、go-keyring、cbor、zip/7z |
| 前端 | React 19 + TypeScript + Vite 7 |
| 扩展 | Manifest V3（原生 JS + Shadow DOM） |

---

## 🚀 快速开始

环境要求：Go ≥ 1.25、Node.js ≥ 20、[Wails CLI](https://wails.io/docs/gettingstarted/installation)。

```bash
# 1. 前端依赖
cd frontend && npm install && cd ..

# 2. 开发（前端热重载；顺带生成 frontend/wailsjs 绑定）
wails dev

# 3. 生产构建 → build/bin/（macOS 产出 localpass.app）
wails build
```

> `frontend/wailsjs/` 是 Wails 自动生成的绑定，已加入 `.gitignore`。首次克隆后必须执行一次 `wails dev` / `wails build`（或单独 `wails generate module`），否则单独跑 `npm run build` 会因缺少类型定义失败。

```bash
# 打包浏览器扩展 → dist/LocalPass-Extension-<ver>.zip（带结构校验 + sha256）
./scripts/package-extension.sh

# 打包安装包 → dist/
./scripts/package-macos.sh                 # universal + dmg（可 --sign / --notarize）
./scripts/package-windows.sh               # NSIS 安装包（需 mingw-w64 + makensis）
./scripts/package-windows.ps1              # Windows 本机构建（推荐）
./scripts/package-linux.sh                 # ubuntu 22.04 容器内编译 + deb

# 版本号自检（main.go ↔ 扩展 manifest ↔ tag）
./scripts/check-version.sh v2.3.0
```

签名、公证、CI 细节见 [docs/PACKAGING.md](docs/PACKAGING.md)。CI 是两条线：`ci.yml` 管主干/PR 的
格式、单测、版本一致性与构建冒烟；`release.yml` 在打 tag 后自动出三平台安装包 + 扩展 zip + `SHA256SUMS`，
建 Release 并把资产挂上去（`git tag v2.3.0 && git push origin v2.3.0`）。

---

## 📖 使用

### 首次使用

1. 启动应用 → 设置强主密码（**无找回机制**，请牢记；建议另存恢复码）
2. 解锁：主密码，或在设置中开启 Touch ID
3. 导入旧数据：「导入」页选择 CSV 或 ZIP/7z 压缩包
4. 配置同步（可选）：「云端同步」页填 WebDAV（坚果云需用**应用密码**，登录密码会一直 401）

### 配对浏览器扩展

1. 桌面端「浏览器插件」页 → **提取并打开插件目录**（覆盖 `~/Downloads/LocalPass-Extension`）
2. `chrome://extensions` → 打开「开发者模式」→「加载已解压的扩展程序」→ 选该目录
3. 回桌面端点 **复制到剪贴板**（完整令牌只经此出口；界面只显示 `前4…后4`）
4. 打开扩展弹窗 → 粘贴令牌 → 保存
5. 确认 `chrome://extensions` 卡片上的版本与桌面端一致（当前 `2.3.0`）；不一致说明加载的是旧副本，点刷新，或移除多余副本

> 令牌 60 秒后从剪贴板自动清空（仅在内容仍是该令牌时）。重新生成令牌后旧令牌立即失效，扩展需重新配对。

### 后台运行

```bash
# 日常：设置 → 后台服务 → 「切换到服务模式」，界面自动关闭，无需终端
LocalPass --service                 # 无窗口常驻，扩展随时可用
LocalPass --service --ask-password  # 钥匙串无密钥时交互输入
LocalPass --status                  # 运行状态 / 是否解锁 / 累计请求
LocalPass --stop                    # 优雅停止
LocalPass --help                    # 全部参数
```

| 参数 | 说明 |
|---|---|
| `--service, -s` | 后台服务模式，只提供扩展用的本地 API |
| `--addr 127.0.0.1:4848` | 监听地址（扩展固定访问 4848，改端口需同步改扩展） |
| `--keyring` / `--no-keyring` | 是否优先用系统钥匙串解锁（默认启用） |
| `--ask-password` | 强制交互输入主密码（不回显） |
| `--password-stdin` | 从标准输入读主密码，适合脚本 / LaunchAgent |
| `--remember` | 解锁后把密钥写入系统钥匙串，下次免密启动 |
| `--sync-every 15m` | 周期同步间隔，`0` 关闭（默认 15m） |
| `--idle-lock 30m` | 空闲多久清空内存密钥，`0` 不清空（默认 0） |
| `--log <path>` | 日志文件，`-` 输出到标准错误 |

日志：`~/.localpass/service.log`。完整架构与 API 参考见 [docs/PROJECT.md](docs/PROJECT.md)。

### 扩展在页面上做什么

| 场景 | 行为 |
|---|---|
| 聚焦登录框 | 右侧弹出账号候选（需桌面端已解锁），点选后校验指纹 / 系统密码再填充 |
| 提交登录表单 | 右上角弹「保存密码」确认框：**10 秒倒计时**，数到 0 收起但暂存保留，角标继续亮 `1` |
| 忽略或关掉卡片 | 点工具栏图标 → 「保存到 LocalPass」（自动改用登录暂存）；也可展开「这个站点为什么没存上？」跑诊断 |
| 通行密钥登录 | 弹「使用通行密钥登录」，按钮为「取消 / 使用此密钥」（无密钥时为「取消 / 转交系统」） |
| 桌面端未运行 | 保存走加密离线队列，桌面端恢复后自动补写；弹窗内显示待写入条数 |

---

## 📁 项目结构

```
├── main.go                 # 入口：CLI 解析、窗口、服务模式分派
├── app.go                  # 全部对外 Go 方法（Wails Bind）
├── service.go              # 服务模式：本地 HTTP API 装配
├── service_switch.go       # 界面模式 ↔ 后台服务模式切换
├── updater_app.go          # 更新检查与安装包下载（Wails 绑定入口）
├── internal/               # 自包含子系统，不放进 main 包
│   ├── autostart/          #   开机自启（LaunchAgent / 注册表 / XDG）
│   ├── svcproc/            #   服务进程：探活、终止、拉起（unix + windows）
│   ├── tray/               #   系统托盘（图标 + 菜单），只依赖三方法 Host 接口
│   └── uiwatchdog/         #   WebKit 卡死检测（ui-hang.log + 重启）
├── core/                   # 核心：加密、存储、合并、审计、TOTP、Passkey、本地服务
│   ├── crypto.go           #   Argon2id + AES-256-GCM
│   ├── envelope.go         #   信封加密（hv=2）
│   ├── storage.go store.go #   密码库读写、条目 CRUD
│   ├── merge.go dedupe.go  #   多端合并、重复 ID 收敛
│   ├── purge.go migrate.go #   彻底删除标记、旧格式迁移
│   ├── server.go           #   本地 API（来源白名单 + 配对令牌）
│   ├── audit.go            #   审计日志
│   └── totp.go passkey.go  #   TOTP / WebAuthn
├── sync/                   # 同步提供方（WebDAV 实现，OneDrive 占位）
├── browser-extension/      # Manifest V3 扩展（background / content_script / popup / icons）
├── frontend/               # React 19 + TS + Vite（components/ 为各页面与弹窗）
├── build/                  # Wails 构建资源与图标（appicon.png、icon.ico）
├── scripts/                # 三平台打包、扩展打包、版本校验
├── docs/                   # PROJECT / PACKAGING / screenshots（界面图）
└── .github/workflows/      # ci.yml（PR 校验）+ release.yml（打 tag 出包并发版）
```

根目录的测试按主题合并：`app_test.go`（App 层单元）、`vault_flow_test.go`（信封加密 / KDF / 墓碑）、`sync_flow_test.go`（WebDAV 同步）、`service_flow_test.go`（CLI、模式切换、本地 API）。

---

## 🔐 数据与安全模型

本机数据都在 `~/.localpass/`：

| 文件 | 内容 |
|---|---|
| `vault.dat` | 加密密码库（条目、回收站、修改历史、清除标记） |
| `config.json` | 配置与扩展配对令牌（`0600`） |
| `audit.json` | 审计日志（最近 1000 条） |
| `service.log` | 服务模式日志 |
| `ui-hang.log` | 界面卡死检测记录（仅触发时生成） |

- 备份只需复制 `vault.dat`；**主密码或恢复码丢了就打不开**，没有后门
- 本地 API 只监听 `127.0.0.1`，三道闸：`Origin` 必须是 `chrome-extension://` / `moz-extension://`；除 `/api/status` 外必须携带 `X-LocalPass-Token`（常量时间比较，未配置一律拒绝）；凭据只走**应用层加密通道**（令牌派生 HKDF-SHA256，逐消息 AES-256-GCM，nonce + 时间戳防重放）——本机抓包只能看到密文
- 被拒请求会记下来源地址与端口、`Origin`、`User-Agent`、方法与路径、令牌状态；连发的探测聚合成一条告警，界面顶部横幅 + toast，并同时发系统通知
- 令牌明文存于 `config.json`，同一用户下的其它进程可读；回环为明文 HTTP —— 这是「同机同用户」的固有边界

---

## 🧪 测试

```bash
go test ./core/... .         # 130 个测试：加密 / 迁移 / 合并 / 审计 / 本地服务准入 / 看门狗…
go test -race ./core/... .   # 竞态检查
go vet ./core/... .          # 静态检查
cd frontend && npm run build # tsc 类型检查 + vite 构建
```

---

## ⚠️ 已知限制

- OneDrive 同步仍是占位实现，请使用 WebDAV
- Passkey 为软件模拟（attestation `none`），不是硬件密钥
- 托盘图标只有图标 + 三级菜单（显示主窗口 / 锁定 / 退出），没有实时状态文案；关闭「关窗驻留」后关窗即退出
- 服务模式的自动解锁依赖钥匙串里已有密钥（先用界面解锁一次并勾选「记住」）
- 加密格式 `hv=2`：升级后**旧版本客户端无法读取**，多设备请一并升级
- 更新不做静默安装：校验过的安装包只是被下载并打开，安装仍由你完成（macOS 拖进「应用程序」/ Windows 运行 NSIS / Linux `dpkg -i`）
- 内网后台（如路由器）把登录按钮做成非标准控件的情况已覆盖 `div` / `img` 形态；仍存不进时用弹窗里的「诊断当前页面」定位
- 新设备若已自建库，与云端是两份不同的库：在「云端同步 → 接入云端库」输入云端库主密码或恢复码即可合并接入

---

## 🌐 界面语言

桌面端界面支持中文与英文：首次启动跟随系统语言，可在「设置 → 关于 LocalPass」切换（解锁页也有切换入口），选择会被记住。

---

## 📚 文档

- [docs/PROJECT.md](docs/PROJECT.md) — 架构图、API 参考、完整使用指南
- [docs/PACKAGING.md](docs/PACKAGING.md) — 三平台打包、签名与公证

## 📄 License

内部项目，未指定开源许可。
