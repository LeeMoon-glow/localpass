# LocalPass 项目文档

> 本地优先的跨平台密码管理器桌面应用，附浏览器自动填充扩展。

- 版本: v1.0.0（开发中）
- 技术栈: Wails v2 (Go 1.25) + React 19 + TypeScript + Vite
- 支持平台: macOS（含 Touch ID）、Windows（含 Hello 预留）

---

## 目录

1. [项目概述](#1-项目概述)
2. [系统架构](#2-系统架构)
3. [模块详解](#3-模块详解)
4. [API 参考](#4-api-参考)
5. [使用指南](#5-使用指南)
6. [已知限制与安全注意](#6-已知限制与安全注意)

---

## 1. 项目概述

LocalPass 是一个**本地优先**的密码管理器：

- 所有密码数据以 AES-256-GCM 加密后存储在本地 `~/.localpass/vault.dat`，云端仅同步加密密文，主密码永不上传。
- 桌面端（Wails）提供完整的密码库管理界面，并通过本地 HTTP 服务与浏览器扩展通信。
- 浏览器扩展（Manifest V3）提供网页自动填充、自动保存、Passkey 拦截与生物识别验证。

### 核心能力一览

| 能力 | 说明 |
|---|---|
| 加密存储 | Argon2id 密钥派生 + AES-256-GCM 认证加密 |
| 主密码 / 生物识别解锁 | Touch ID（macOS LocalAuthentication）或系统密码 |
| 密码管理 | 增删改查、收藏、标签、修改历史、安全笔记、信用卡条目 |
| TOTP 2FA | 6 位动态验证码，支持二维码图片扫码录入 |
| Passkey | 软件级 WebAuthn 实现（ECDSA P-256），支持站点创建/登录 |
| 浏览器扩展 | 自动填充、保存前用户确认、已保存账号去重、Passkey 拦截、指纹验证、一键停用开关 |
| 数据导入/导出 | CSV（Chrome/Edge/Firefox/Bitwarden/1Password）、ZIP/7z、CSV 导出 |
| 云端同步 | WebDAV 多端「拉取-合并-推送」，基于时间戳+墓碑的冲突合并 |
| 审计日志 | 记录扩展/认证/密码库三类操作，可开关，最多保留 1000 条 |
| 自动锁定 | 可配置无操作超时（默认 5 分钟）自动锁定 |

---

## 2. 系统架构

### 2.1 总体架构图

```mermaid
graph TB
    subgraph 桌面端 Wails App
        FE[React 前端<br/>frontend/src]
        BE[Go 后端<br/>App 结构体 app.go]
        CORE[core 包<br/>加密/存储/合并/审计/TOTP/Passkey]
        SYNC[sync 包<br/>WebDAV 提供方]
        KGRING[(OS Keyring<br/>go-keyring)]
        VAULT[(vault.dat<br/>AES-256-GCM 密文)]
        CONF[(config.json<br/>明文偏好)]
        AUDITLOG[(audit.json<br/>审计日志)]
        SRV[Local HTTP Server<br/>127.0.0.1:4848]
        TOUCHID[Touch ID<br/>CGo LocalAuthentication]
    end

    subgraph 浏览器
        EXT[Manifest V3 扩展]
        EXT_CS[content_script.js<br/>表单填充/WebAuthn 拦截]
        EXT_BG[background.js<br/>代理/离线队列]
        EXT_WA[webauthn_inject.js<br/>页面主世界注入]
    end

    subgraph 云端
        WEBDAV[(WebDAV 服务器<br/>data.vault)]
    end

    FE -- "Wails Bind 调用" --> BE
    BE --> CORE
    CORE --> VAULT
    CORE --> AUDITLOG
    BE --> CONF
    BE --> KGRING
    BE --> TOUCHID
    BE --> SRV
    SRV -. "HTTP + CORS" .-> EXT_BG
    EXT_BG --> EXT_CS
    EXT_CS --> EXT_WA
    CORE -- "加密密文上传/下载" --> WEBDAV
    SYNC --> WEBDAV
```

### 2.2 启动与解锁流程

```mermaid
sequenceDiagram
    participant U as 用户
    participant FE as React 前端
    participant BE as Go 后端(App)
    participant C as core 包
    participant K as OS Keyring

    alt 首次使用
        U->>FE: 输入主密码
        FE->>BE: InitVault(password)
        BE->>C: DeriveKey(Argon2id)
        BE->>C: SaveVault(AES-256-GCM 加密空密码库)
        BE->>K: keyring.Set(主密钥 Hex)
        BE->>BE: server.Start() 启动本地 HTTP 服务
    else 常规解锁
        U->>FE: 输入主密码 / 点击生物识别
        FE->>BE: UnlockVault / UnlockWithBiometrics
        BE->>K: 生物识别: keyring.Get(密钥)
        BE->>C: LoadVault(解密校验)
        BE->>BE: server.Start() + 后台同步
    end
```

### 2.3 云端同步流程

```mermaid
flowchart TD
    A[触发同步<br/>解锁/保存/手动] --> B[遍历所有已配置 Provider]
    B --> C{远程文件存在?}
    C -- 否 --> D[首次同步, 稍后推送]
    C -- 是 --> E[下载加密密文]
    E --> F{用本地密钥能解密?}
    F -- 否 --> F2[跳过推送并回报原因<br/>防止覆盖云端]
    F -- 是 --> G[MergeVaults 合并<br/>字段级合并 + 历史并集 + OpLog 去重]
    G --> H[本地保存合并结果]
    H --> I[加密后推送到所有 Provider]
```

WebDAV 细节（`core/provider_webdav.go`）：

- 保存配置时就地验证：`PROPFIND` 校验凭据 → 云端无文件则**立即完成首次上传**；失败返回可读错误并回滚配置；
- 文件信息优先 `HEAD`，服务器不支持（405/501）或没给 `Content-Length` 时回退 `PROPFIND` 解析 `getcontentlength` / `getlastmodified`；
- 401/403 归一为 `ErrRemoteAuth`（提示坚果云必须用「应用密码」），404 归一为 `ErrRemoteFileNotFound`；
- **目录自动补建**：PUT 返回 404/409/403 时，先 `PROPFIND` 确认目标目录是否存在 —— 只对缺失的层级 `MKCOL` 后重试一次；服务商预置根目录（坚果云 `/dav/`）绝不发 `MKCOL`（它对已存在根目录返回 403，会被误判成认证失败）；
- **状态码语义**：401 才是凭据问题（坚果云实测：错密码/空密码/无凭据均返回 401）；403 表示服务端拒绝本次操作（写权限/限流/路径），错误里会带上服务端返回的说明片段；
- 地址规范化：合并重复斜杠、清理 `./..`、误填文件名时剥离、中文目录百分号编码；
- 同步失败不再只写日志，`TriggerManualSync` 会把各 provider 的原因汇总成错误返回给界面。

### 2.4 浏览器扩展通信流程

```mermaid
flowchart LR
    subgraph 页面
        WA[webauthn_inject.js<br/>改写 navigator.credentials]
    end
    subgraph 扩展
        CS[content_script.js<br/>Shadow DOM UI]
        BG[background.js<br/>消息代理/离线队列]
    end
    subgraph 桌面端
        SRV[127.0.0.1:4848]
    end

    WA -- postMessage --> CS
    CS -- chrome.runtime.sendMessage --> BG
    BG -- fetch HTTP --> SRV
    SRV -- Touch ID 验证 --> TOUCH[LocalAuthentication]
    SRV --> VAULT[(加密密码库)]
```

#### 保存密码的捕获链路

登录/注册后提示「保存密码」比自动填充更容易踩坑：很多站点（如坚果云）是**服务端 POST 表单**，
提交即跳转，弹窗时机只有一瞬。扩展因此不依赖单一事件：

```mermaid
flowchart TB
    A[submit 捕获] --> S[抓取账号+密码]
    B[点击 登录/注册/下一步] --> S
    C[密码框回车] --> S
    D[pagehide / beforeunload] --> S
    S --> T[写入 sessionStorage<br/>lp_pending_save_v1 · 10 分钟]
    T --> U{页面是否跳走}
    U -- 未跳走 AJAX --> V[600ms 后原地弹确认]
    U -- 已跳走 --> W[目标页加载后读取暂存并弹确认]
    V --> X[/api/save 落库/]
    W --> X
```

要点：

- 捕获到凭据先落 `sessionStorage`，**再**考虑弹窗 —— 页面卸载后凭据不丢，由目标页续上；
- 表单内 `type=submit` 按钮的点击只做静默暂存，提示交给 `submit` 事件，避免图形验证码阶段提前误弹；
- 同站点同账号已存在时区分「更新密码」与「已保存跳过」；扩展自己填充过的字段打 `data-lp-filled`，不再提示保存；
- 桌面端未连接/锁定会明确 toast，并把暂存留住，下次进入该站点可重试；
- 回归测试见 `test/extension/`（Playwright，9 个断言）。

### 2.5 后台运行与服务模式

同一份二进制有两条运行路径，区别只在「要不要 WebView」：

| | GUI 模式 | 服务模式（`--service`） |
|---|---|---|
| 入口 | `LocalPass`；设置页「切换到服务模式」 | `LocalPass --service`；设置页同一按钮拉起 |
| 界面 | Wails + WebView（≈150MB+） | 无窗口（实测 RSS ≈40MB） |
| 本地 API | 解锁后启动 | 启动即监听 |
| 解锁方式 | 主密码 / 触控 ID | 系统钥匙串 → `--password-stdin` → 交互输入 |
| 退出 | 关窗最小化驻留 / 菜单退出 | 设置页「停用服务模式」/ `--stop` / SIGTERM |

```mermaid
flowchart TB
    A[LocalPass 启动] --> B{命令行参数}
    B -- 无参数 / --background --> C[GUI: Wails + WebView]
    B -- --service --> D[服务模式: 纯 Go 常驻]
    B -- --status / --stop --> E[管理已运行的服务]
    C --> F[解锁后 Start 本地服务]
    C -. 关窗 .-> C2[最小化驻留，服务不停]
    D --> G[钥匙串/主密码解锁 → Start 本地服务]
    G --> H[周期同步 + 空闲锁定 + 内存回收]
    D --> I[写 ~/.localpass/service.pid]
```

关键实现：

- `main.go`：自实现参数解析（`parseCLI`），忽略 macOS 从 Finder 注入的 `-psn_*`，未知参数静默跳过。
- `service.go`：服务模式运行器。日志默认写 `~/.localpass/service.log`（超 2MB 轮转一次），状态写 `service.pid`，`--status` 用 `/api/status` 做健康检查，`--stop` 发 SIGTERM 并等进程真正退出。
- `app.go`：`beforeClose` 在「已解锁 + 开启驻留」时最小化而不是退出；`QuitApp` 置位 `quitting` 后调用 `runtime.Quit`，保证菜单退出不被驻留逻辑拦下；`LockAndReload` 供菜单锁定使用。
- `service_switch.go`（进程操作交给 `internal/svcproc`）：**一键切换**（设置页按钮，不需要终端）。
  - 切入：把 DEK 写入系统钥匙串 → **先停掉界面自己的监听**（端口只有一份）→ `Setsid`/`DETACHED_PROCESS` 拉起 `--service` → 探活并核对 pid 后才退出界面；任何一步失败都把界面自己的服务起回来。
  - 切回：对后台进程发 SIGTERM → 等进程真正退出 → 重试绑定端口，由界面进程接管。
  - 命令行的 `--service` / `--status` / `--stop` 仍然保留，供脚本、开机自启与排障使用。
- `internal/autostart`：开机自启一律以 `--service` 注册（macOS LaunchAgent / Windows Run 键 / Linux XDG autostart），内存代价最小。
- `core/server.go`：`Start(addr)` 幂等且先 `net.Listen` 再 `Serve`，端口占用返回错误而不是 `panic`；服务端设 `ReadHeaderTimeout/ReadTimeout/WriteTimeout/IdleTimeout`，并统计请求数用于空闲判定。

安全取舍：

- 服务模式默认 `--keyring`：密钥来自 GUI 解锁时写入的系统钥匙串。**钥匙串里没有密钥时服务无法自动解锁**，日志会提示改用 `--ask-password`。
- `--idle-lock` 默认关闭。开启后空闲超时会清空内存密钥，扩展开始收到 401，直到重启服务并重新解锁（`--status` 可看到「已锁定」）。
- 监听地址默认 `127.0.0.1:4848`；扩展写死了该端口，改 `--addr` 需同步改扩展，命令行会打印提示。

---

## 3. 模块详解

### 3.1 目录结构

```
localPass/
├── main.go                 # Wails 入口，绑定 App
├── app.go                  # App 结构体：全部对外 Go 方法（Wails Bind）
├── service.go              # 服务模式：本地 HTTP API 装配
├── service_switch.go       # 界面模式 ↔ 后台服务模式切换
├── updater_app.go          # 更新检查 / 安装包下载（Wails 绑定入口）
├── internal/               # 自包含子系统（不放进 package main，可独立测试）
│   ├── autostart/          # 开机自启：LaunchAgent / 注册表 / XDG autostart
│   ├── svcproc/            # 服务进程探活 / 终止 / 拉起（unix + windows）
│   ├── tray/               # 系统托盘：图标 + 菜单，只依赖 BackendHost 三方法接口
│   └── uiwatchdog/         # WebKit 主线程卡死检测与自救
├── wails.json              # Wails 项目配置
├── go.mod / go.sum         # Go 依赖
├── core/                   # 核心业务逻辑（无 UI 依赖）
│   ├── crypto.go           # Argon2id 派生 + AES-256-GCM 加解密
│   ├── envelope.go         # vault.dat 信封头（MAGIC + 版本 + 盐/密钥槽）
│   ├── vaultkey.go         # 信封加密：DEK、密钥槽、恢复码、改密、v1 升级
│   ├── storage.go          # Vault/PasswordItem v2 模型 + 持久化
│   ├── identity.go         # 同平台同账号身份键（域名+用户名）
│   ├── history.go          # 字段 diff / 版本重放 / 合并 helpers
│   ├── store.go            # 统一写入漏斗 + 历史/OpLog/恢复
│   ├── migrate.go          # v1 → v2 存量迁移
│   ├── history_store_test.go # 信封/迁移/重放/合并单测
│   ├── config.go           # Config 偏好模型 + 读写
│   ├── server.go           # 本地 HTTP 服务(127.0.0.1:4848) + CORS
│   ├── cloud_sync.go       # CloudProvider 接口 + SyncManager
│   ├── provider_webdav.go  # WebDAV 同步提供方
│   ├── merge.go            # 多端密码库冲突合并
│   ├── audit.go            # 审计日志管理
│   ├── totp.go             # TOTP 验证码生成
│   ├── passkey.go          # 软件 Passkey 生成
│   ├── webauthn_handler.go # WebAuthn create/get 响应构造(CBOR/COSE)
│   ├── csv_import.go       # 多格式 CSV 解析导入
│   ├── touchid_darwin.go   # macOS Touch ID (CGo)
│   ├── touchid_darwin.m    # Objective-C LocalAuthentication 实现
│   └── touchid_fallback.go # 非 macOS 回退
├── sync/                   # 独立同步提供方（另一套接口，未接入主流程）
│   ├── provider.go
│   ├── webdav.go           # gowebdav 实现
│   └── onedrive.go         # 预留接口，暂未启用
├── browser-extension/      # Manifest V3 浏览器扩展
│   ├── manifest.json
│   ├── content_script.js   # 表单填充 UI + WebAuthn 拦截 + 自动保存
│   ├── background.js       # 消息代理 + AES-GCM 加密离线队列
│   ├── webauthn_inject.js  # 页面主世界注入，改写 navigator.credentials
│   ├── popup.html / popup.js
├── frontend/               # React 19 + TS + Vite
│   └── src/
│       ├── App.tsx         # 布局：解锁页 + 侧边栏导航
│       └── components/     # Passwords/Favorites/Import/Sync/Extension/AuditLog/Settings/TOTPDisplay
├── build/                  # Wails 构建资源（图标、windows info）
├── scripts/                # 三平台打包、扩展打包、版本校验
└── build-ext.sh            # 扩展打包脚本 → LocalPass-Extension.zip
```

根目录的 Go 测试按主题合并，避免一个功能一个文件：

| 文件 | 覆盖 |
|---|---|
| `app_test.go` | App 公开方法的单元测试（合并/导入/令牌脱敏/扩展脚本静态断言/托盘图标 embed/更新检查） |
| `vault_flow_test.go` | 信封加密、KDF 参数升级、恢复码、墓碑与跨设备传播 |
| `sync_flow_test.go` | WebDAV 同步：配置、首传、串行化、失败不落库、会话变更丢弃 |
| `service_flow_test.go` | CLI 解析、状态文件、模式切换、本地 API 准入 |

### 3.2 数据模型

```mermaid
classDiagram
    class Vault {
        +int schemaVersion
        +[]PasswordItem items
        +[]Operation oplog
    }
    class PasswordItem {
        +string id
        +string type
        +string title
        +string username
        +string password
        +string url
        +string notes
        +bool isFavorite
        +string totpSecret
        +[]string tags
        +string identityKey
        +int64 ver
        +int64 deletedAt
        +map~string,int64~ fieldTs
        +[]ItemVersion versions
        +PasskeyData passkey
    }
    class ItemVersion {
        +string vid
        +int64 v
        +int64 ts
        +string src
        +string dev
        +[]FieldDiff diffs
        +ItemSnapshot snap
    }
    class FieldDiff {
        +string f
        +string o
        +string n
    }
    class Operation {
        +string opId
        +int64 ts
        +string op
        +string itemId
        +[]FieldDiff diffs
    }
    class PasskeyData {
        +string credentialId
        +string privateKey
        +string rpId
        +string userHandle
        +string userName
    }
    class Config {
        +int autoLockMinutes
        +bool enableBiometrics
        +bool enableAuditLog
        +string vaultPath
        +map~string,map~string,string~ multiSync
    }
    class AuditLog {
        +string id
        +int64 timestamp
        +string type
        +string action
        +string target
        +string status
        +string reason
    }
    Vault o-- PasswordItem
    PasswordItem o-- ItemVersion
    ItemVersion o-- FieldDiff
    Vault o-- Operation
    PasswordItem o-- PasskeyData
```

存储位置：

| 文件 | 内容 | 安全性 |
|---|---|---|
| `~/.localpass/vault.dat` | 加密密码库（信封头 MAGIC+版本+密钥槽 → DEK 加密的 schemaVersion=2 JSON，单文件含条目+全量版本+OpLog） | 权限 0600，密文；v1 存量首次解锁自动备份 `vault.dat.bak.v1-*` 后升级为 hv=2 |
| `~/.localpass/config.json` | 偏好与同步配置 | 明文（不含主密码） |
| `~/.localpass/audit.json` | 审计日志 | 明文 |
| OS Keyring (`LocalPassApp`/`vaultKey`) | 派生主密钥 Hex（供生物识别解锁） | 系统安全存储 |

### 3.3 安全设计

| 环节 | 方案 |
|---|---|
| 密钥派生 | Argon2id，**新槽 t=3 / m=128MiB / p=4 / key=32B**，每个密钥槽独立随机盐；参数名写在槽的 `kdf` 字段里，读库时按槽内参数派生（老槽 `argon2id-1-64M-4` 仍可打开，并在下次用主密码解锁时原地升级） |
| 信封加密 | 正文用随机 32B 数据密钥 DEK 加密（AES-256-GCM，12B nonce 前置）；主密码与恢复码各自派生 KEK 包裹 DEK，存在文件头「密钥槽」里 |
| 密钥槽 | `password`（主密码）、`recovery`（恢复码，20B 随机 → base32 32 字符，展示为 XXXX-XXXX-…）；改主密码只重新包裹 DEK，正文不重写 |
| 库标识 | 文件头 `vid`（UUID），多端据此判断「云端是不是同一份库」，无需先解密 |
| 生物识别 | 系统 LocalAuthentication（Touch ID / 系统密码），失败即拒绝 |
| 内存保护 | 锁定后清空 `activeKey`/`vault`，停止本地服务 |
| 剪贴板 | 提供 `ClearClipboard` 清理接口 |
| 扩展离线数据 | AES-GCM 加密后存 chrome.storage.local，每分钟重试上报 |

---

## 4. API 参考

### 4.1 Wails 绑定方法（Go → 前端）

所有方法定义于 `app.go` 的 `App` 结构体，前端通过 `frontend/wailsjs/go/main/App.js` 调用。

#### 密码库生命周期

| 方法 | 签名 | 说明 |
|---|---|---|
| `IsVaultInitialized` | `() bool` | 密码库文件是否已存在 |
| `InitVault` | `(password string) error` | 用主密码创建空密码库 |
| `UnlockVault` | `(password string) error` | 主密码解锁，触发后台同步 |
| `UnlockWithBiometrics` | `() error` | 生物识别解锁（需 keyring 中已有密钥） |
| `IsUnlocked` | `() bool` | 当前内存中是否已解锁 |
| `Lock` | `()` | 清空内存密钥并停止本地服务 |

#### 密码条目管理

| 方法 | 签名 | 说明 |
|---|---|---|
| `GetPasswords` | `() ([]core.PasswordItem, error)` | 返回未删除条目（脚本/排障用；界面列表请用 `GetLibrary`） |
| `GetLibrary` | `() (LibrarySnapshot, error)` | **列表页的唯一入口**：在同一把读锁内返回 `{ items, deleted, twinIds }`，保证「全部项目」与「回收站」来自同一份快照；`twinIds` 标出回收站里在全部项目中另有同站点+账号副本的条目 |
| `AddPassword` | `(item core.PasswordItem) error` | 新增；同平台同账号（域名+用户名均非空）自动合并并留痕，空字段不清空旧值，收藏粘性置顶；无差异为 no-op，不落盘；**若同身份的条目在回收站里，则复活它并合并新数据**（带原 ID 的保存同样如此），避免「回收站 + 全部项目」各留一条 |
| `UpdatePassword` | `(item core.PasswordItem) error` | 更新；所有字段变更记入版本链 |
| `DeletePassword` | `(id string) error` | 软删除（DeletedAt 墓碑 + 快照，可回放恢复） |
| `HardDeletePassword` | `(id string) error` | 物理擦除（含全部历史，仅用于明确的彻底清除） |

### 本地服务（浏览器扩展）准入

所有 `/api/*` 请求经过三道闸（`core/server.go` 的 `guard` + `core/cryptchan.go` 的 `secure`）：

| 闸 | 规则 |
|---|---|
| 来源 | 带 `Origin` 的请求必须是 `chrome-extension://` / `moz-extension://`；网页来源一律 403（预检同样），CORS 只回显扩展来源，不再 `Access-Control-Allow-Origin: *` |
| 令牌 | 除 `/api/status` 外必须带 `X-LocalPass-Token`（或 `Authorization: Bearer`），与 `config.json` 里的 `extensionToken` 常量时间比较；未配置令牌时一律拒绝 |
| 加密通道 | 除预检与 `/api/status` 外，请求必须带 `X-LP-Enc: v1` / `X-LP-Nonce` / `X-LP-Ts`，请求与响应体都是 AES-256-GCM 密文（密钥由令牌 HKDF 派生）。缺头的老扩展返回 **426**，解密失败／时间戳越界／nonce 重放返回 400 |

#### 加密通道（`core/cryptchan.go` ↔ `browser-extension/chan.js`）

| 项 | 说明 |
|---|---|
| 根密钥 | `K = HKDF-SHA256(ikm=配对令牌, salt=空, info="localpass-ext-v1")`，32 字节 |
| 每请求密钥 | `K_req = HKDF-SHA256(ikm=K, salt=请求 nonce, info="lp-req")`；响应同理用 `info="lp-res"` |
| 传输编码 | 请求体 / 响应体是 `base64url(密文‖tag)`；GET/HEAD 无请求体（fetch 禁止），响应仍加密 |
| 防重放 | 服务端校验 `X-LP-Ts` 在 ±120 秒内，并缓存已用 nonce（上限 8192 条，超限先清过期再整体重置） |
| 不加密的端点 | `OPTIONS`（无响应体）与 `/api/status`（只报运行状态、不含凭据，供扩展弹窗探活） |
| 跨语言一致性 | `core/cryptchan_test.go` 与 `browser-extension/test/chan_test.mjs` 共用同一组固定向量；CI 两条都跑 |

为什么不做 TLS：浏览器不会信任回环地址上的自签证书，扩展也无法给 `fetch` 装自定义 CA，
`https://127.0.0.1` 只会换成证书错误，所以在应用层做。

#### 准入失败留痕与告警

被拒请求（403/401、预检被拒、加密通道失败）都会记录：

- 审计日志（`EXTENSION`/DENIED 或 FAILED）：**来源地址与端口、`Origin`、`User-Agent`、方法与路径、令牌状态**（缺失／不匹配／有效但来源被拒）；
- 控制台日志与 `service.log` 按秒节流，避免被扫描器刷爆；
- 首次失败后 3 秒窗口内的连发事件聚合成一条 `AuthFailureSummary`，经 `AlertFunc` 回调：
  GUI 模式弹出界面横幅 + toast，并发系统通知；服务模式只落审计与日志。

`/api/passwords` 仍需 `domain` 参数，且该参数不能是公共后缀（`com` / `co.uk` 等），否则
`?domain=com` 就能一次列走该后缀下的全部条目。

令牌交付方式：完整值**只存在于 Go 侧**。界面（`GetExtensionTokenMasked`）只拿 `前4…后4`，
复制走 `CopyExtensionToken`——主进程直接写系统剪贴板，令牌不进 WebView/DOM，60 秒后按内容比对自动清空。
扩展弹窗已配对后同样只回显脱敏值，`input` 不再填入完整令牌。

| `RestorePassword` / `RestoreDeleted` | `(id string) error` | 恢复已删除条目；若已存在同平台同账号活条目则拒绝（防重复，需先合并） |
| `PurgeLegacyPhantoms` | `() (int, error)` | 一次性清理 v1 迁移留下的「占位墓碑」（标题是占位文案且无任何数据）；返回清理条数，无命中为 no-op |
| `GetItemHistory` | `(id string, offset, limit int) (ItemHistoryResult, error)` | 条目版本链（倒序分页） |
| `PreviewVersion` | `(id string, ver int64) (*core.PasswordItem, error)` | 预览某版本内容 |
| `RestoreVersion` | `(id string, ver int64) error` | 回放到历史版本（追加新版本，误覆盖找回） |
| `GetDeletedItems` | `() ([]core.PasswordItem, error)` | 已删除墓碑列表 |
| `GetOpLog` | `(itemID string, since int64, limit int) ([]core.Operation, error)` | 操作日志（可按条目/时间过滤） |
| `GetVaultMeta` | `() (VaultMeta, error)` | 数据版本 + 条目/墓碑/版本计数 |

#### 偏好设置

| 方法 | 签名 | 说明 |
|---|---|---|
| `GetAutoLockMinutes` / `SetAutoLockMinutes` | `int` / `(int) error` | 自动锁定分钟数，0=永不 |
| `GetEnableBiometrics` / `SetEnableBiometrics` | `bool` / `(bool) error` | 生物识别开关 |
| `GetEnableAuditLog` / `SetEnableAuditLog` | `bool` / `(bool) error` | 审计日志开关 |
| `GetVaultPath` | `() string` | 密码库路径 |
| `SelectVaultDirectory` | `() (string, error)` | 系统目录选择器 |
| `SetVaultPath` | `(newDir string, moveData bool) error` | 迁移密码库（move=移动/copy=保留备份；目录 0700 / 文件 0600） |
| `GetVaultInfo` | `() VaultInfo` | 文件大小等信息 |
| `RevealInFinder` | `() error` | 在文件管理器中定位密码库 |

#### 后台服务（一键切换）

| 方法 | 签名 | 说明 |
|---|---|---|
| `EnterServiceMode` | `() error` | 写钥匙串 → 让出端口 → 拉起 `--service` → 探活成功后退出界面；失败则恢复界面服务 |
| `ExitServiceMode` | `() error` | 停掉后台进程并等其退出，重试绑定端口，由界面接管本地接口 |
| `GetServiceStatus` | `() ServiceStatus` | 当前模式、接口状态、后台进程 pid / 地址、驻留与自启开关 |
| `GetKeepInBackground` / `SetKeepInBackground` | `bool` / `(bool) error` | 关窗后是否最小化驻留 |
| `IsAutoStartSupported` / `GetAutoStart` / `SetAutoStart` | `bool` / `bool` / `(bool) error` | 开机自启（以 `--service` 静默启动） |

#### 导入导出

| 方法 | 签名 | 说明 |
|---|---|---|
| `ImportCSV` | `(csvContent string) (*core.CSVImportResult, error)` | 解析 CSV（自动识别 4 种格式） |
| `ImportArchive` | `(fileName, base64Data, password string) (*core.CSVImportResult, error)` | 解压 ZIP/7z（支持加密压缩包）提取首个 CSV 导入 |
| `ExportCSV` | `(password string) (string, error)` | 校验主密码后导出 CSV |
| `SelectAndReadImage` | `() (string, error)` | 选择二维码图片并返回 Base64 Data URL |

#### TOTP / Passkey

| 方法 | 签名 | 说明 |
|---|---|---|
| `GenerateTOTP` | `(secret string) (string, error)` | 生成 6 位 TOTP 码（RFC 6238） |
| `GeneratePasskey` | `(rpId, userName string) (*core.PasskeyData, error)` | 生成软件 Passkey（ECDSA P-256） |

#### 云端同步

| 方法 | 签名 | 说明 |
|---|---|---|
| `TriggerManualSync` | `() error` | 对所有 Provider 执行拉取-合并-推送 |
| `ConfigWebDAV` | `(url, username, password string) error` | 兼容入口，内部等价于 `UpdateSyncConfig("webdav", …)` |
| `UpdateSyncConfig` | `(provider string, settings map[string]string) error` | 保存同步配置 + 校验凭据 + 首次上传 |
| `DiagnoseSync` | `(provider string) (string, error)` | 按 OPTIONS→PROPFIND→HEAD 探测并返回可读报告（只读请求） |
| `GetVaultSecurityInfo` | `() VaultSecurityInfo` | 加密格式（v1/v2）、库标识、是否有恢复码、槽位数量、是否已锁定 |
| `VerifyMasterPassword` | `(password string) bool` | 用密钥槽校验主密码（不做密钥比对） |
| `ChangeMasterPassword` | `(old, new string) error` | 只重新包裹 DEK，正文与历史不重写 |
| `GenerateRecoveryCode` | `() (string, error)` | 生成恢复码（替换旧码），返回值仅此一次可见 |
| `RemoveRecoveryCode` | `() error` | 移除恢复槽，之后只能用主密码 |
| `UnlockWithRecoveryCode` | `(code string) error` | 用恢复码解锁（忘记主密码时） |
| `CheckCloudVault` | `(provider string) (CloudVaultInfo, error)` | 只读云端明文头：格式/库标识/是否同一份库/是否有恢复槽 |
| `JoinCloudVault` | `(provider, secret, mode string) error` | 用远端主密码或恢复码接入云端库，`mode=merge\|replace` |
| `UpdateSyncConfig` | `(provider string, settings map[string]string) error` | 保存同步配置（空 map 表示删除该 Provider） |
| `GetSyncConfig` | `() map[string]map[string]string` | 读取同步配置 |
| `GetRemoteFileInfo` | `(provider string) (*core.RemoteFileInfo, error)` | 远端文件元数据 |
| `GetRemoteUserInfo` | `(provider string) (string, error)` | 远端账户信息 |

#### 浏览器扩展

| 方法 | 签名 | 说明 |
|---|---|---|
| `DetectBrowsers` | `() []string` | 检测已安装浏览器（Chrome/Edge/Brave） |
| `ExportExtension` | `() (string, error)` | 导出扩展文件到 `~/Downloads/LocalPass-Extension` 并打开 |

#### 更新检查

| 方法 | 签名 | 说明 |
|---|---|---|
| `GetUpdateInfo` | `() core.UpdateInfo` | 取当前结果（首次调用会真查一次，之后 10 分钟内走缓存） |
| `CheckForUpdate` | `(force bool) core.UpdateInfo` | 「检查更新」按钮；`force` 绕过缓存 |
| `DownloadUpdate` | `() (core.UpdateDownload, error)` | 下载当前平台安装包 → 校验 → 唤起安装程序 |

实现要点（`core/updater.go` + `updater_app.go`）：

| 项 | 说明 |
|---|---|
| 数据源 | `GET https://api.github.com/repos/{repo}/releases/latest`，只认非 draft / 非 prerelease（beta 不会推给所有人） |
| 版本比较 | 点分数字，容忍 `v` 前缀与 `-pre` / `+build` 后缀；任一侧解析失败一律「不提醒」 |
| 缓存 | 10 分钟，失败结果同样缓存（断网连点不必每次等满超时） |
| 超时 | JSON 查询 12 秒；安装包下载 15 分钟（慢网十几 MB 要几分钟） |
| 进度 | `UpdateChecker.OnProgress` 回调 → `update:progress` 事件 → 按钮显示百分比 |
| 校验 | 下载时同步算 SHA-256，与同 Release 的 `SHA256SUMS` 比对；不一致直接删文件报错。该文件来自同一发布，能挡传输损坏，但不是防篡改的信任根 |
| 不静默安装 | macOS 无签名替换运行中的 `.app` 极易「已损坏」，Windows/Linux 也需用户确认，因此只「下载 + 打开」 |
| 关闭方式 | 环境变量 `LOCALPASS_NO_UPDATE_CHECK=1`；服务模式（无 GUI ctx）本身不检查 |
| 隐私 | 只发一次匿名 HTTPS 请求，不带设备标识、令牌或库内容 |

#### 其他

| 方法 | 签名 | 说明 |
|---|---|---|
| `GetAuditLogs` | `() []core.AuditLog` | 获取审计日志 |
| `ClearAuditLogs` | `() error` | 清空审计日志 |
| `ClearClipboard` | `()` | 清空系统剪贴板 |

### 4.2 本地 HTTP API（浏览器扩展用）

服务地址 `http://127.0.0.1:4848`，仅桌面端解锁后启动，锁定即停止。带 `Access-Control-Allow-Origin: *`；为免任何网页一次拉走整库，`/api/passwords` 必须带 `domain`（缺省返回 400）。

| 端点 | 方法 | 请求体 | 响应 | 说明 |
|---|---|---|---|---|
| `/api/passwords?domain=` | GET | — | `PasswordItem[]` | 按同站匹配（主机相同或父子域）；`domain` 必填 |
| `/api/save` | POST | `PasswordItem` | `{"success": true}` | 新增/合并保存条目 |
| `/api/status` | GET | — | `{ok, unlocked, addr, uptimeSeconds, requests}` | 健康检查，`--status` 与管理页用它 |
| `/api/webauthn/create` | POST | `{rpId, rpName, userId, userName, userDisplayName, challenge, origin}` | WebAuthn create 响应 | 构造 Passkey 并存库 |
| `/api/webauthn/get` | POST | `{rpId, challenge, origin, credentialId?}` | WebAuthn get 响应 | 用库中 Passkey 签名 |
| `/api/verify` | POST | — | `{"success": true}` | 触发 Touch ID 验证（自动填充前） |

失败时返回 `{"error": "..."}` 或 HTTP 401/500；`/api/passwords` 未解锁返回 401。

### 4.3 扩展内部消息协议

`content_script.js` ↔ `background.js` 通过 `chrome.runtime.sendMessage` 通信：

| 消息 type | 方向 | 载荷 | 作用 |
|---|---|---|---|
| `FETCH_PASSWORDS` | CS→BG | `{domain}` | 拉取站点凭据 |
| `SAVE_PASSWORD` | CS→BG | `PasswordItem` | 保存；失败入离线队列 |
| `WEBAUTHN_CREATE` | CS→BG | create payload | 创建 Passkey |
| `WEBAUTHN_GET` | CS→BG | get payload | Passkey 登录 |
| `VERIFY_AUTH` | CS→BG | — | 生物识别验证 |

页面主世界 ↔ content script 通过 `window.postMessage` 的 `LP_WEBAUTHN_*_REQ/_RES` 事件桥接（`reqId` 配对）。

### 4.4 数据模型字段

#### PasswordItem

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | UUID v4 |
| `type` | string | `password` / `secure_note` / `credit_card` / `passkey` |
| `title` | string | 标题 |
| `username` / `password` | string | 账号 / 密码 |
| `url` | string | 站点地址 |
| `notes` | string | 备注 |
| `isFavorite` | bool | 收藏 |
| `totpSecret` | string | Base32 TOTP 密钥 |
| `tags` | string[] | 标签 |
| `history` | PasswordHistory[] | v1 遗留只读，读取后迁移进 `versions`，新写入不再产生 |
| `identityKey` | string | 同平台同账号判重键 `type\|host\|user` |
| `ver` / `fieldTs` / `versions` | int64 / map / ItemVersion[] | 条目版本 + 逐字段时间戳 + 全量版本链（无限保留） |
| `deletedAt` | int64 | 非空=已删除墓碑，靠 `RestoreDeleted/RestoreVersion` 恢复 |
| `updatedAt` / `createdAt` | int64 | Unix 毫秒时间戳 |
| `passkey` | PasskeyData | 软件 Passkey（type=passkey 时） |

#### CSVImportResult

| 字段 | 类型 | 说明 |
|---|---|---|
| `total` / `imported` / `skipped` | int | 统计 |
| `errors` | string[] | 跳过原因（如「密码为空，已跳过」） |

#### 支持的 CSV 导入格式

| 来源 | 列 |
|---|---|
| Chrome / Edge | `name, url, username, password` |
| Firefox | `url, username, password, httpRealm, ...`（标题从 URL 推导） |
| Bitwarden | `type, name, notes, login_uri, login_username, login_password` |
| 1Password | `title, website, username, password, notes` |

---

## 5. 使用指南

### 5.1 环境要求

| 组件 | 版本 |
|---|---|
| Go | ≥ 1.25 |
| Node.js | ≥ 20（Vite 7 要求） |
| Wails CLI | v2（`go install github.com/wailsapp/wails/v2/cmd/wails@latest`） |
| macOS | 需要 WebView2 替代组件不适用；macOS 用系统 WebView（Touch ID 需 macOS 10.15+） |
| Windows | WebView2 Runtime（Wails 自动处理） |

### 5.2 开发运行

```bash
# 安装前端依赖
cd frontend && npm install && cd ..

# 热重载开发（前端改动即时生效）
wails dev

# 生产构建
wails build

# 打包浏览器扩展
./build-ext.sh   # 产出 LocalPass-Extension.zip
```

> `wails dev` 时会另起开发服务器（默认 http://localhost:34115），可在浏览器中调试前端并直接调用 Go 方法。

### 5.3 用户使用指南

#### 首次使用

1. 启动应用，进入「初始化密码库」页。
2. 设置强主密码（**无找回机制，遗忘即数据不可恢复**）。
3. 创建后自动解锁；主密钥同时写入系统钥匙串，供后续生物识别解锁。

#### 解锁

- **密码解锁**：输入主密码。
- **生物识别解锁**：需先在「设置」中开启生物识别，且至少用密码解锁过一次（保证 keyring 中有密钥）。解锁时弹出 Touch ID / 系统密码验证。

#### 后台运行

三种「让扩展一直可用」的姿势，按占用从高到低：

1. **关窗驻留（默认）**：点关闭按钮不退出，窗口最小化到 Dock / 任务栏，本地服务继续运行；点击图标恢复。窗口最小化期间不计入空闲自动锁定，否则扩展会立刻失效。不想驻留就在「设置 → 后台服务 → 关窗后驻留」关掉。
2. **独立服务进程（推荐）**：在「设置 → 后台服务」点**切换到服务模式**即可，界面会自动关闭，无需终端。无窗口、不加载 WebView，实测常驻 RSS 约 40MB（界面进程 150MB 以上）。

   切换时会把 DEK 写入系统钥匙串，后台进程靠它自动解锁；重新打开应用即可在设置页「停用服务模式」，把接口交回界面。

   需要脚本化时仍可用命令行：

   ```bash
   LocalPass --service                    # 用系统钥匙串里的密钥自动解锁
   LocalPass --service --ask-password     # 交互输入主密码（不回显）
   echo "$PW" | LocalPass --service --password-stdin --remember   # 顺带写入钥匙串
   LocalPass --status                     # 运行状态 / 是否已解锁 / 累计请求
   LocalPass --stop                       # 优雅停止
   ```

   日志：`~/.localpass/service.log`；状态：`~/.localpass/service.pid`。
   可选 `--sync-every 15m`（默认）做周期云同步、`--idle-lock 30m` 空闲清空内存密钥（默认关闭）。

3. **开机自启**：「设置 → 后台服务 → 开机自启」开启后，登录时以服务模式静默启动（macOS LaunchAgent `cn.localpass.agent`、Windows `HKCU\...\Run`、Linux `~/.config/autostart`）。自启依赖钥匙串里已有密钥 —— 先用 GUI 解锁一次即可。

#### 管理密码

- 「全部密码」：新增/编辑/删除条目；每次密码/TOTP 等字段变更自动记入版本链，编辑页可看修改历史并一键恢复；「🗑️ 已删除可恢复」列出墓碑条目一键恢复。
- 「收藏」：查看收藏条目。
- 条目支持：类型切换（密码/安全笔记/信用卡）、TOTP 密钥与二维码扫码录入（选择二维码图片自动解析）、Passkey 创建。
- 删除为软删除（DeletedAt 墓碑 + 快照），靠历史回放恢复；彻底清除需显式调用 `HardDeletePassword`。

#### 导入导出

- **导入**：「导入密码」页 → 粘贴 CSV 内容，或选择 ZIP/7z 压缩包（可含加密压缩密码）→ 查看导入统计（总条数/成功/跳过及原因）。
- **导出**：设置页中导出 CSV，需再次输入主密码确认。

#### 浏览器扩展

1. 打开「浏览器插件」页 → 点击「导出扩展」→ 文件夹自动打开。
2. 在浏览器加载已解压扩展：`chrome://extensions` → 开启开发者模式 → 「加载已解压的扩展程序」→ 选择 `~/Downloads/LocalPass-Extension`。
3. 保持桌面端已解锁，扩展即可：
   - 在密码输入框聚焦时弹出凭据菜单，选择后触发 Touch ID 验证并自动填充；
   - 登录表单提交时**先弹窗请求用户确认**，确认后才保存；该站点下同名账号**已保存过则自动跳过**（不弹确认、不重复保存）；桌面端离线时确认后的保存进入加密离线队列，每分钟重试；
   - 拦截 `navigator.credentials.create/get`，提供 LocalPass 软件 Passkey（取消/失败自动回退系统 WebAuthn）。
4. 点击扩展图标可查看连接状态（绿=服务在线已解锁，红=未连接/已锁定），并可通过「启用 LocalPass」开关**随时停用/恢复**扩展（关闭后停止自动填充、保存与 Passkey 拦截，Passkey 请求回退系统处理）。

#### 云端同步（WebDAV）

1. 准备任意 WebDAV 服务器（如坚果云、Nextcloud、群晖）。
2. 「云端同步」页 → 填写 WebDAV URL、用户名、密码 → 测试连接。
3. 同步模式：
   - **自动**：每次保存/解锁后自动后台同步；
   - **手动**：仅手动点击同步。
4. 同步策略：字段级合并（password/TOTP 各取最新，互不覆盖）+ 版本/OpLog 历史并集；真正的字段组合追加合并版本 + `OpMerge`（两侧已一致时不追加，重复同步幂等）；等时间戳 tie-break 取字典序大值，保证两侧收敛；删除墓碑仅当晚于对方全部改动时生效（删改冲突自动复活，不丢数据）；远端文件为加密密文 `data.vault`。
5. 并发规则：`App.mu`（RWMutex）串行化全部 vault 读写与同步的合并落盘；同步的网络下载不持锁，前台写入不阻塞。

#### 其他设置

- **自动锁定**：设定无操作超时（0 = 永不）。
- **审计日志**：开启后记录扩展访问、认证、密码库操作，最多 1000 条，可清空。
- **密码库位置**：可迁移到自定义目录（选择「移动」或「复制保留备份」）。
- **密码库信息**：查看文件路径与大小，可在访达中定位。

---

## 6. 已知限制与安全注意

### 安全注意（生产化前必须处理）

1. **密钥与恢复码**：主密码只用于包裹数据密钥（DEK），改主密码不再重写正文；恢复码是独立随机凭据，等价于「另一把钥匙」，丢失后无法找回（可重新生成，旧码立即失效）。v1 存量库首次解锁会自动备份并升级到 hv=2，**升级后旧版本客户端无法读取**（会提示文件头版本不受支持）。
   - **KDF 参数升级同样单向**：v2.0.5 起新槽用 `argon2id-3-128M-4`，旧库（`argon2id-1-64M-4`）在下次**手输主密码**解锁时自动升级（升级前留 `vault.dat.bak.kdf-<ts>` 备份）。升级后 ≤2.0.4 的客户端解不开该库（它们只会按固定旧参数派生），多设备请一并升级。Touch ID / 钥匙串解锁拿不到主密码，不会触发升级。
   - 槽里的 KDF 参数是可被篡改的输入：读取时会做合理性检查（t 1–16、内存 8 MiB–1 GiB、p 1–64，超出则按旧参数回退），同步合并时也不会采纳本机无法安全派生的槽。
2. **本地服务只对扩展开放**：接口不再回 `Access-Control-Allow-Origin: *`，只对扩展来源（`chrome-extension://` / `moz-extension://`）回显，普通网页的跨域请求直接 403；除 `/api/status` 外所有接口都要带配对令牌（`config.json` 里的值，界面只显示掩码，可复制到剪贴板或更换），令牌比较走常量时间。`/api/passwords` 仍必须带 `domain`（不能整库拉取），域名匹配为「同站或父子域」，相似域名（`evil-example.com`）拿不到 `example.com` 的条目。服务模式会把「解锁状态 + 本地接口」保持得更久，风险窗口相应变长；不需要长期驻留时请 `--stop` 或关闭「关窗后驻留」。
3. **keyring 存密钥 Hex**：主密钥以 Hex 明文存于 OS keyring，安全性依赖系统钥匙串。
4. **配置明文**：`config.json` 含 WebDAV 密码，为明文存储。

### 功能限制

| 项 | 状态 |
|---|---|
| OneDrive 同步 | 暂未支持，设置页只提供 WebDAV |
| Windows Hello 生物识别 | 暂未接入，Windows 上仍用主密码解锁 |
| Passkey | 软件模拟（无 TPM/SE），attestation 为 `none`，兼容性取决于站点策略 |
| 自动填充 | 只处理 `type=password` 的字段；页面嵌在 iframe 里时由子框架上报，弹窗统一在顶层显示 |
| 保存捕获 | 登录框在跨域 iframe 里时由子框架捕获后转交顶层；`sessionStorage` 暂存按 origin 生效 |
| 多端同步（跨库） | 新设备若已自建密码库，与云端是两份不同的库（DEK 不同）。在「云端同步 → 接入云端库」里输入云端库的主密码或恢复码即可合并接入，接入后两台设备同一份库；**无法在不知道云端凭据的情况下静默合并**（这是有意的） |
| WebDAV 凭据 | 坚果云必须用「应用密码」（账户 → 安全选项 → 添加应用），登录密码会持续 401 |
| 坚果云根目录 | `/dav/` 根目录**可读不可写**（PROPFIND 207 / PUT 404），程序会自动改写到 `/dav/LocalPass/` 并创建该目录；填了子目录则按用户填的来 |
| 坚果云 409 | 父目录不存在时文件请求返回 **409**（不是 404），程序把 404/409 都视为「尚不存在」，首次同步会自动建目录 |
| 服务模式自动解锁 | 依赖系统钥匙串中已有密钥；无钥匙串时需 `--ask-password` 或 `--password-stdin` |
| 服务模式空闲锁定 | 开启后扩展会拿到 401，需重启服务重新解锁（`--status` 显示「已锁定」） |
| 托盘图标 | 支持：菜单栏/通知区常驻，菜单为「显示主窗口 / 锁定密码库 / 退出」；同时保留最小化到 Dock/任务栏的驻留方式 |
