# LocalPass v2.3.1 — 安全加固变更说明

发布日期：2026-12-26 · 基于 v2.3.0

本次为安全加固版本，集中修复源码审计中确认的 **1 项高危、3 项中危、6 项低危/纵深加固问题**。
桌面端与浏览器扩展版本号同步升至 **2.3.1**，升级后请重新加载浏览器扩展（扩展通信协议未变，配对令牌无需重新生成）。

---

## 一、高危修复

### H1 · 浏览器扩展 DOM XSS → 配对令牌泄露与 WebAuthn 消息伪造

- **原问题**：`content_script.js` 的 `window.postMessage` 监听只校验 `event.source === window`，未校验 `event.origin`；页面可控的 `rpId` / `userName` 等字段未转义直接拼入 `showConfirmDialog` 的 `innerHTML`。任意网页可注入 HTML 到扩展 Shadow DOM，并伪造 WebAuthn 创建/签名请求。
- **修复**：
  - 消息监听增加 `event.origin === window.location.origin` 校验；新增 `isValidWebAuthnPayload()`，要求 `rpId` 为当前页面主机名或其父域、`origin` 与当前页一致。
  - 新增 `safeDialogDesc()` 统一转义弹窗正文（仅白名单 `<br/>`、`<b>` 标签）；`showConfirmDialog` 的标题与按钮文案、`showPasskeySelector`、自动填充菜单插值一并转义。
  - `background.js` 的 `WEBAUTHN_CREATE` / `WEBAUTHN_GET` 使用 `sender.origin` 二次复核 `rpId` 归属。

## 二、中危修复

### M1 · `config.json` / `audit.json` 以 0644 落盘

- **原问题**：包含明文 `ExtensionToken` 与 WebDAV 应用密码的配置文件、记录访问来源的审计日志以世界可读权限写入。
- **修复**：`core/config.go` 新增 `writePrivateFile()`（0600 写入 + 显式 `Chmod` 收紧历史 0644 文件）与 `EnsurePrivateDir()`；`SaveConfig`、`AuditManager.saveLogs`、`~/.localpass` 初始化及 `SetVaultPath` 统一使用。

### M2 · 扩展诊断面板明文发送完整配对令牌

- **原问题**：`popup.js` 在无需鉴权的 `GET /api/status` 上附带 `X-LocalPass-Token`，同机抓包即可获知完整令牌。
- **修复**：`apiJson()` 移除令牌读取与请求头。

### M3 · `GetFavicon` 受限 SSRF

- **原问题**：图标抓取允许回环、内网与云元数据地址，且跟随重定向时未复核目标。
- **修复**：`core/favicon.go` 接入 `faviconSafeDial`，拨号前解析 DNS 并用 `netip` 校验公网可路由性（拒绝回环、私有段、链路本地、CGNAT、保留/文档段），只连接已校验的 IP，覆盖每一跳重定向；`discover()` 限制图标 `href` 为同站父子域；`parseSiteURL()` 拒绝 IP 字面量。

## 三、低危与纵深加固

| 编号 | 位置 | 修复内容 |
|---|---|---|
| L1 | `core/updater.go`、`.github/workflows/release.yml` | 取消「校验和缺失仍下载」降级：`SHA256SUMS` 缺失/无效一律硬失败；新增 GitHub 主机白名单并逐跳复核重定向；新增 Ed25519 签名信任根能力（客户端 `SigningPubKey` + `SHA256SUMS.sig`，CI 在配置 `UPDATE_SIGNING_KEY` 时签名发布） |
| L2 | `launch_installer_windows.go`、`launch_installer_unix.go`、`core/updater.go` | Windows 改用 `ShellExecuteW` 直接打开安装包，消除 `cmd /c start` 的 shell 元字符解析；资产名限定 `[A-Za-z0-9._-]` 且长度 ≤128 |
| L3 | `core/provider_webdav.go`、`app.go` | 新增 `NormalizeWebDAVConfig()`，从 `https://user:pass@host/` 提取凭据回填独立字段并置 `u.User = nil`，落盘前规范化，错误信息不回显原始 URL |
| L4 | `core/security.go` | `clientAddr()` 移除 `X-Forwarded-For` 优先逻辑，只采信 TCP 连接对端 `r.RemoteAddr`，防止审计来源伪造 |
| L5 | `core/server.go`、`go.mod` | 删除手写公共后缀黑名单，改用 `golang.org/x/net/publicsuffix` 完整 PSL；`hostMatches()` 增加 eTLD+1 一致性校验，IP 字面量仅精确匹配 |
| L6 | `core/webauthn_handler.go`、`core/verify_proof.go`、`core/server.go`、扩展 | 校验 `origin` 必须属于 `rpId` 且 `rpId` 为可注册域；`clientDataJSON` 改用 `json.Marshal` 结构化编码；`/api/verify` 签发 60 秒 HMAC 短时凭证，`/api/webauthn/get` 强制校验后才允许私钥签名 |

## 四、验证结果

- `go build . ./core ./sync ./internal/...`、`go vet ./core`、`GOOS=windows GOARCH=amd64 go build` 均通过。
- `./scripts/check-version.sh v2.3.1` 版本一致性通过（桌面端、扩展、tag 均为 2.3.1）。
- `go test ./...`：`localpass`、`core`、`internal/*` 全部通过；新增回归测试覆盖文件权限、SSRF 拦截、更新签名与资产名、WebDAV 凭据剥离、代理头忽略、PSL 域名边界、WebAuthn origin 绑定与二次验证凭证。
- 浏览器扩展全部 JS 通过 `node --check`；隔离 Node harness 验证弹窗 HTML 转义与令牌头移除。
- 说明：既有 `scratch/testzip.go` 未使用 `os` import 导致的 `localpass/scratch` 编译失败与本次改动无关（`scratch/` 已被 `.gitignore` 排除，不进入 CI 与发行版）。

## 五、升级与后续建议

1. 升级桌面端到 2.3.1 后，在浏览器扩展页重新提取并加载 2.3.1 扩展；配对令牌继续有效，无需重新配对。
2. 如需启用更新包的公钥验签信任根：生成 Ed25519 密钥对，将私钥配置为 GitHub Actions secret `UPDATE_SIGNING_KEY`，并将公钥 32 字节 hex 填入 `core/updater.go` 的 `updateSigningPubKeyHex` 后重新发版。当前已生效的是强制 `SHA256SUMS` + 主机白名单 + 逐跳校验。
