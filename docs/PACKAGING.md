# 打包与分发

三个平台都有脚本，产物统一落在 `dist/`。版本号只有一个来源：`main.go` 里的 `appVersion`，
脚本会把它注入 `Info.plist` / `exe` 资源 / 安装包文件名，不会再出现「app 写 2.1.3、安装包叫 1.0.0」。

```bash
./scripts/package-macos.sh            # dist/LocalPass-<ver>-universal.dmg
./scripts/package-windows.sh          # dist/LocalPass-<ver>-windows-amd64-setup.exe
./scripts/package-linux.sh            # dist/localpass_<ver>_amd64.deb
```

## macOS

```bash
./scripts/package-macos.sh --arch universal                 # Intel + Apple Silicon
./scripts/package-macos.sh --arch arm64
./scripts/package-macos.sh --sign "Developer ID Application: Name (TEAMID)"
./scripts/package-macos.sh --sign "..." --notarize          # 需 APPLE_ID / APPLE_TEAM_ID / APPLE_APP_PASSWORD
```

脚本做的事：临时把版本写进 `wails.json` 的 `info.productVersion`（退出时还原）→ `wails build -platform darwin/<arch> -clean`
→ 修 `Info.plist`（版本、`CFBundleName` / `CFBundleDisplayName` 改成 `LocalPass`）→ **重签**
→ 校验签名 → `hdiutil` 出 DMG（内含 `Applications` 软链 + `首次打开说明.txt`）→ 可选 `notarytool` 公证 + `stapler` 附票据。

> **改完 `Info.plist` 必须重签**。`wails build` 结束时会用 adhoc 自签一次，之后脚本又改了 plist，
> 签名就和 plist 对不上了；arm64 上内核会拒绝执行，用户看到的是「已损坏，无法打开」，
> 而且 `xattr -dr com.apple.quarantine` 也救不回来（签名字节本身不成立）。
> 无证书时脚本会用 `codesign --force --sign -` 重签，签完再 `--verify --strict`，不过就中断打包。

未签名（adhoc）包的后果：Gatekeeper 仍会拦（未公证），但包本身是有效签名——
去掉隔离属性后可以正常运行。正式分发给不特定用户，需要 Developer ID 证书并公证，才能免掉这一步。

公证需要的环境变量：

| 变量 | 说明 |
|---|---|
| `APPLE_ID` | Apple 开发者账号邮箱 |
| `APPLE_TEAM_ID` | 团队 ID（开发者后台可查） |
| `APPLE_APP_PASSWORD` | App 专用密码（appleid.apple.com 生成，不是登录密码） |

## Windows

macOS 上交叉编译：

```bash
brew install mingw-w64 makensis
./scripts/package-windows.sh
```

Windows 本机（推荐，工具链更顺）：

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
choco install nsis -y
.\scripts\package-windows.ps1
```

`wails build -platform windows/amd64 -nsis` 会调用 NSIS 生成安装程序。未做 Authenticode 签名时
SmartScreen 会报「未知发布者」，正式分发要代码签名证书 + `signtool sign`。
目标机需要 WebView2 运行时（Win10 1803+ 一般已带；NSIS 脚本可选引导安装，见 `wails build -webview2`）。

## Linux

WebKitGTK 版本敏感（Ubuntu 22.04 = 4.0，24.04 = 4.1），所以默认走容器：

```bash
./scripts/package-linux.sh                # ubuntu:22.04 容器内编译 + dpkg-deb 组包
./scripts/package-linux.sh --no-docker    # 已在 Linux 且依赖齐全时
```

产出 `.deb` 的运行时依赖是 `libgtk-3-0` + `libwebkit2gtk-4.0-37`；编译时用 `-tags webkit2_40`。

编译期还需要三样东西：

| 依赖 | 为什么 |
|---|---|
| `build-essential`（gcc） | `wails build` 强制 `CGO_ENABLED=1`，即使项目里没有 cgo 包也会编 `runtime/cgo` |
| `libgtk-3-dev` / `libwebkit2gtk-4.0-dev` | `wails/v2/pkg/assetserver/webview` 在 Linux 上就是 cgo，`wails build` 带 `desktop,production` 标签时直接 `pkg-config --cflags gtk+-3.0 webkit2gtk-4.0` |
| `pkg-config` | 上面那步的查找工具 |

注意：单跑 `go build -tags webkit2_40` 走不到这套 cgo（文件集不同），验证 Linux 打包请用 `wails build`。

## 发布（CI 全自动）

两条流水线，各管一段：

| 工作流 | 触发 | 干什么 |
|---|---|---|
| `.github/workflows/ci.yml` | push 到 `main`、任意 PR、手动 | gofmt / `go vet` / 单测 / 扩展静态检查 / 版本一致性 + 一次完整 Linux 打包 |
| `.github/workflows/release.yml` | push tag `v*`、手动 | 版本校验 → 单测 → 三平台安装包 + 扩展 zip → 创建 GitHub Release |

### 发一版

```bash
# 1. 改版本号（三处必须一致，check-version.sh 会拦）
#    main.go: const appVersion = "X.Y.Z"
#    browser-extension/manifest.json: "version": "X.Y.Z"
#    README.md 里「当前版本：**X.Y.Z**」（只告警不阻断）

./scripts/check-version.sh vX.Y.Z   # 本地先对一遍，参数传 tag 名

git commit -am "release: vX.Y.Z" && git push
git tag vX.Y.Z && git push origin vX.Y.Z
```

tag 推上去后 CI 会：

1. `guard`：校验 tag 与 `main.go` / 扩展 `manifest.json` 一致，不一致直接红，不浪费时间打三平台；
2. `test`：`go test ./...`；
3. 三平台并行构建：

   | job | runner | 产物 |
   |---|---|---|
   | `macos` | `macos-14` | `LocalPass-<ver>-universal.dmg` |
   | `windows` | `windows-latest` | `LocalPass-<ver>-windows-amd64-setup.exe`（NSIS） |
   | `linux` | `ubuntu-22.04` | `localpass_<ver>_amd64.deb` |
   | `extension` | `ubuntu-22.04` | `LocalPass-Extension-<ver>.zip` |

4. `publish`：汇总全部产物 → 生成 `SHA256SUMS` → 按实际拿到的资产拼下载表 → 建 Release 并挂上所有资产。
   产物是一次性的，重跑同名 tag 会覆盖同名资产。

> **macOS 出包开关**：`macos` job 受仓库变量 `ENABLE_MACOS_RUNNER` 控制，未开启时该 job 跳过，
> Release 照发，下载表里不会出现不存在的文件。这期间 dmg 用本地脚本出包后手动挂上去：
>
> ```bash
> gh release upload <tag> dist/LocalPass-<ver>-universal.dmg --clobber
> # 没有 gh 就在 Release 页面点 Attach binaries
> ```
>
> 开启方式：Settings → Secrets and variables → Actions → Variables 新增 `ENABLE_MACOS_RUNNER=true`，
> 这个 job 就会跑，dmg 也会自动进 Release。

只想验证三平台链路、不想发版时：用 `workflow_dispatch` 手动跑 release（`publish` 会因 ref 不是 tag 自动跳过）。

> 若创建 Release 报 403：仓库 Settings → Actions → General → Workflow permissions 里
> 至少要允许工作流申请写权限（本流水线显式声明了 `permissions: contents: write`）。
> fork 来的 PR 天然拿不到写权限，`publish` 也只在 tag 上跑，不受影响。

### 签名与公证的 Secrets（可不配）

| Secret | 用途 | 不配的后果 |
|---|---|---|
| `MACOS_CERT_P12` | Developer ID 证书（base64 后的 .p12） | 出 adhoc 包，拷到别的机器被 Gatekeeper 拦 |
| `MACOS_CERT_PASSWORD` | 上面 .p12 的密码 | 同上 |
| `MACOS_SIGN_IDENTITY` | 如 `Developer ID Application: Name (TEAMID)` | 不签名 |
| `APPLE_ID` / `APPLE_TEAM_ID` / `APPLE_APP_PASSWORD` | `notarytool` 公证 | 不公证；首次打开要右键「打开」 |

Windows 的 Authenticode 目前没接（需 EV/OV 证书 + `signtool`），未签名包会触发 SmartScreen「未知发布者」。

### 扩展包

```bash
./scripts/package-extension.sh     # dist/LocalPass-Extension-<ver>.zip
./build-ext.sh                     # 同一个脚本的旧入口，保留兼容
```

脚本会先跑 `check-version.sh` 对齐版本，再校验 zip 里 `manifest.json` 在**顶层**、图标与三个脚本齐全
（多套一层文件夹是最常见的「扩展加载失败」原因），最后打印 sha256。

## 需要留意的几件事

1. **Bundle ID 一旦发布就不要改**。当前是 wails 模板生成的 `com.wails.localpass`，
   它与 macOS 钥匙串里那条 `LocalPassApp / vaultKey` 的访问控制绑定；换 ID 会让已有用户
   重新授权钥匙串，服务模式自动解锁会失效一次。要改就在首次对外发布前改。
2. **升级安装不会清数据**：库、配置、日志都在 `~/.localpass`，DMG 覆盖安装不影响。
   卸载也一样，需要彻底清除时手动删这个目录。
3. **首次运行未签名/未公证包**：`xattr -dr com.apple.quarantine /Applications/LocalPass.app`
   可绕 Gatekeeper，但这是给自用/内测的临时手段，别写进用户文档当正式方案。
4. **签名与钥匙串**：adhoc 换到 Developer ID 签名后，应用身份变了，钥匙串会重新询问授权，
   属于预期行为。
