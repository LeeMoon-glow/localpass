package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"localpass/core"
	"localpass/internal/autostart"
	"localpass/internal/tray"
	"localpass/internal/uiwatchdog"

	"github.com/bodgit/sevenzip"
	"github.com/google/uuid"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/yeka/zip"
	"github.com/zalando/go-keyring"
)

// 托盘图标复用应用图标：macOS/Linux 用 64×64 派生 PNG，Windows 用现成的多尺寸 ICO。
// 放在 main 包里 embed，是因为 embed 路径相对源文件，跨包拿不到 build/ 目录。
//
//go:embed build/trayicon.png
var trayIconPNG []byte

//go:embed build/windows/icon.ico
var trayIconICO []byte

const keyringService = "LocalPassApp"
const keyringUser = "vaultKey"

// App struct
//
// 并发规则：a.vault / a.activeKey / a.vaultKey / a.vaultPath / a.config 的一切
// 读写必须持有 a.mu（写用 Lock，纯读用 RLock）。Wails 绑定方法各跑在独立
// goroutine，且 saveAndSync 会起后台同步 goroutine，不加锁会导致版本丢失/data race。
// 内部 helper 以 Locked 结尾表示“调用方已持锁”，禁止内部再加锁（RWMutex 不可重入）。
type App struct {
	mu         sync.RWMutex
	ctx        context.Context
	vaultPath  string
	configPath string
	activeKey  []byte
	vaultKey   *core.VaultKey // 信封加密 v2 的密钥与密钥槽；v1 存量库为兼容模式
	vault      *core.Vault
	server     *core.LocalServer
	config     *core.Config
	updater    *core.UpdateChecker
	syncMgr    *core.SyncManager
	auditMgr   *core.AuditManager
	favicons   *core.FaviconStore

	// appDir 配置/日志所在目录，服务模式与自启脚本都要用。
	appDir string
	// quitting 为 true 表示「用户明确要求退出」，此时关闭窗口不再最小化。
	quitting bool
	// startMinimised 启动时只驻留托盘/后台，不弹窗口（--background）。
	startMinimised bool

	// syncMu 串行化「拉取-合并-推送」整条链路。
	//
	// 以前每次落盘都起一个同步 goroutine，彼此完全并发：同一份库被反复下载/上传
	// （坚果云请求过密会直接 403），而且两个 goroutine 的推送顺序不确定，云端可能
	// 短暂退回旧快照。现在整条链路只允许一轮在跑。
	syncMu sync.Mutex
	// syncPending 记录「同步进行期间又来了新请求」。结束后再补跑一轮，
	// 避免同步途中产生的那次写入被漏推。
	syncPending atomic.Int32
	// session 解锁会话序号：每次解锁/锁定都 +1。同步开始时记下，回来时若已变化
	// （锁定后换了另一份库），就丢弃这次结果，绝不把旧库的合并结果写进新库。
	session uint64
}

// requestSync 异步请求一次同步；已有同步在跑时只记一笔，合并成下一轮。
//
// 刻意不排队：连续 10 次写入只需要「当前这轮 + 最后一轮」，中间轮次的结果会被
// 最后一轮包含（合并总是基于最新内存库），排 10 轮只会把请求量放大 10 倍。
func (a *App) requestSync() {
	a.syncPending.Add(1)
	if !a.syncMu.TryLock() {
		return // 已有同步在跑，它结束时会看到 pending 并补跑
	}
	go func() {
		for {
			for a.syncPending.Swap(0) > 0 {
				if err := a.triggerSync(); err != nil {
					fmt.Printf("[Sync] %v\n", err)
				}
			}
			a.syncMu.Unlock()
			// 解锁后再看一眼：上面判断与解锁之间可能刚好来了新请求，
			// 那时它的 TryLock 会失败，必须由这里接手，否则这次写入就漏推了。
			if a.syncPending.Load() == 0 || !a.syncMu.TryLock() {
				return
			}
		}
	}()
}

// deviceIDLocked returns the stable per-device ID（调用方须已持锁）。
func (a *App) deviceIDLocked() string {
	if a.config != nil && a.config.DeviceID != "" {
		return a.config.DeviceID
	}
	return "unknown-device"
}

// NewApp creates a new App application struct
func NewApp() *App {
	home, _ := os.UserHomeDir()
	appDir := filepath.Join(home, ".localpass")
	os.MkdirAll(appDir, 0700)

	app := &App{
		configPath: filepath.Join(appDir, "config.json"),
		appDir:     appDir,
	}
	app.config, _ = core.LoadConfig(app.configPath)
	if app.config == nil {
		app.config = &core.Config{MultiSync: make(map[string]map[string]string)}
	}
	if app.config.DeviceID == "" {
		app.config.DeviceID = uuid.New().String()
		_ = core.SaveConfig(app.configPath, app.config)
	}
	// 扩展访问令牌：没有它，本机任意进程/网页都能读走凭据。首次启动生成一次。
	if strings.TrimSpace(app.config.ExtensionToken) == "" {
		app.config.ExtensionToken = newExtensionToken()
		_ = core.SaveConfig(app.configPath, app.config)
	}
	if app.config != nil && app.config.VaultPath != "" {
		app.vaultPath = app.config.VaultPath
	} else {
		app.vaultPath = filepath.Join(appDir, "vault.dat")
	}
	app.syncMgr = core.NewSyncManager(app.config, app.configPath, app.vaultPath)
	app.auditMgr = core.NewAuditManager(app.config, filepath.Join(appDir, "audit.json"))
	app.favicons = core.NewFaviconStore(filepath.Join(appDir, "favicons"))
	app.server = core.NewLocalServer(app.GetPasswords, app.addPasswordFromExtension, app.auditMgr)
	app.server.IsUnlockedFunc = app.IsUnlocked
	app.server.TokenFunc = app.extensionToken
	// 准入失败主动提示用户：连发的探测会在 core 侧聚合成一条（见 security.go）。
	app.server.AlertFunc = app.notifyAuthFailure
	// 更新检查：只读公开的 Releases 接口，不携带任何本机信息。
	app.updater = core.NewUpdateChecker(appVersion)
	return app
}

// notifyAuthFailure 把「有请求被拒」变成用户看得见的提醒。
//
// 两条通道：
//   - security:alert 事件 → 界面 toast + 顶部告警条（含来源、Origin、UA、次数）；
//   - 系统通知 → 窗口最小化/在后台时也能看到（macOS 需用户授权，未授权时静默失败）。
//
// 只在 GUI 模式有 wails ctx；服务模式没有界面，靠 core 的审计日志与 service.log 留痕。
func (a *App) notifyAuthFailure(sum core.AuthFailureSummary) {
	ctx := a.ctx
	if ctx == nil {
		return
	}
	defer func() { _ = recover() }()

	wailsRuntime.EventsEmit(ctx, "security:alert", sum)
	_ = wailsRuntime.SendNotification(ctx, wailsRuntime.NotificationOptions{
		ID:    "localpass-auth-failure",
		Title: "LocalPass：检测到未授权访问",
		Body: fmt.Sprintf("%d 次本地接口请求被拒绝（%s）。如非本人操作，请立即更换扩展配对令牌。",
			sum.Count, sum.Reason),
	})
}

// newExtensionToken 生成扩展访问令牌（24 字节随机数的十六进制）。
func newExtensionToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// extensionToken 返回当前令牌（供本地服务校验）。调用方无须持锁。
func (a *App) extensionToken() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.config == nil {
		return ""
	}
	return a.config.ExtensionToken
}

// maskExtensionToken 把令牌脱敏成「前 4 … 后 4」，只用于界面展示。
//
// 设计取舍：界面（WebView）从任何接口都拿不到完整令牌。
// 令牌进过 DOM，就等于进了渲染进程内存、可被截图、可被 devtools 翻出来，
// 也违背「不要明文显示」的初衷。所以完整值只在 Go 侧存在：
// 校验走 TokenFunc，交付给插件走系统剪贴板（CopyExtensionToken）。
func maskExtensionToken(tok string) string {
	switch {
	case tok == "":
		return ""
	case len(tok) <= 10:
		return strings.Repeat("•", 8)
	default:
		return tok[:4] + "…" + tok[len(tok)-4:]
	}
}

// embeddedExtensionVersion 读取内嵌扩展的 manifest 版本。
// 不用 appVersion 代替：两者理应同步，但这里要回答的是「浏览器里那份插件是不是这一版」，
// 直接把内嵌清单的版本读出来才可靠。
var (
	extVersionOnce  sync.Once
	extVersionCache string
)

func embeddedExtensionVersion() string {
	extVersionOnce.Do(func() {
		data, err := extensionFS.ReadFile("browser-extension/manifest.json")
		if err != nil {
			return
		}
		var mf struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &mf) == nil {
			extVersionCache = strings.TrimSpace(mf.Version)
		}
	})
	return extVersionCache
}

// GetExtensionClientInfo 返回最近一次接入的浏览器扩展版本。
//
// 用途：用户更新完插件却仍复现旧行为时，这里能直接指出「浏览器里跑的是 v2.1.3」，
// 不用再靠猜是桌面端没换、还是 chrome://extensions 没点重新加载。
func (a *App) GetExtensionClientInfo() core.ExtensionClientInfo {
	current := embeddedExtensionVersion()
	if a.server == nil {
		return core.ExtensionClientInfo{Current: current}
	}
	return a.server.ExtensionClient(current)
}

// GetExtensionTokenMasked 返回脱敏令牌，供「浏览器插件」页展示。
func (a *App) GetExtensionTokenMasked() (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.config == nil {
		return "", errors.New("配置未初始化")
	}
	return maskExtensionToken(a.config.ExtensionToken), nil
}

// extensionClipboardTTL 复制到剪贴板后的自动清空时间。
// 不做自动清空的话，令牌会一直躺在剪贴板里，等着剪贴板历史/其它程序顺手取走。
const extensionClipboardTTL = 60 * time.Second

// frontendCtxKey 是 Wails 往 startup 的 ctx 里塞 frontend 句柄用的键。
// ClipboardSetText/GetText 取不到它时走的是 log.Fatalf——会直接干掉整个进程，
// 所以调用前必须先探一下，宁可返回错误也不能因为剪贴板把应用带走。
const frontendCtxKey = "frontend"

func (a *App) clipboardReady() bool {
	if a.ctx == nil {
		return false
	}
	return a.ctx.Value(frontendCtxKey) != nil
}

// CopyExtensionToken 把完整令牌写入系统剪贴板，供用户粘贴到插件弹窗。
//
// 返回值是自动清空的秒数，供界面提示。剪贴板是令牌唯一的出口：
// 不在界面上明文显示，用户也就没法靠肉眼或截图抄走。
func (a *App) CopyExtensionToken() (int, error) {
	if !a.clipboardReady() {
		return 0, errors.New("当前运行模式不支持剪贴板（后台服务模式请用界面版完成配对）")
	}
	tok := a.extensionToken()
	if tok == "" {
		return 0, errors.New("令牌未初始化")
	}
	if err := wailsRuntime.ClipboardSetText(a.ctx, tok); err != nil {
		return 0, err
	}
	go a.clearExtensionTokenClipboard(tok)
	return int(extensionClipboardTTL / time.Second), nil
}

// clearExtensionTokenClipboard 到点后清空剪贴板，但只清「内容仍是这枚令牌」的情况，
// 免得把用户中途复制的其它东西一起抹掉。
func (a *App) clearExtensionTokenClipboard(tok string) {
	timer := time.NewTimer(extensionClipboardTTL)
	defer timer.Stop()
	<-timer.C
	if !a.clipboardReady() {
		return
	}
	cur, err := wailsRuntime.ClipboardGetText(a.ctx)
	if err != nil || cur != tok {
		return
	}
	_ = wailsRuntime.ClipboardSetText(a.ctx, "")
}

// RotateExtensionToken 重新生成令牌：旧令牌立即失效，扩展需要重新填入。
// 返回脱敏值，完整令牌同样只经剪贴板交付。
func (a *App) RotateExtensionToken() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.config == nil {
		return "", errors.New("配置未初始化")
	}
	tok := newExtensionToken()
	if tok == "" {
		return "", errors.New("生成令牌失败")
	}
	a.config.ExtensionToken = tok
	if err := core.SaveConfig(a.configPath, a.config); err != nil {
		return "", err
	}
	return maskExtensionToken(tok), nil
}

// startLocalServer 启动浏览器扩展用的本地 HTTP 服务（幂等）。
// 端口被占用时只记日志、不终止进程：后台常驻与 GUI 双实例场景下崩溃代价太大。
func (a *App) startLocalServer() {
	a.mu.RLock()
	addr := a.configListenAddrLocked()
	a.mu.RUnlock()
	if err := a.server.Start(addr); err != nil {
		fmt.Printf("[server] %v\n", err)
	}
}

// configListenAddrLocked 读取监听地址（调用方须已持锁）。
func (a *App) configListenAddrLocked() string {
	if a.config == nil {
		return core.DefaultAddr
	}
	return a.config.ListenAddr()
}

// setListenAddr 覆盖本次进程的监听地址（服务模式 --addr 用）。
// 刻意不落盘：扩展把 4848 写死在代码里，把 GUI 一起带偏会造成「扩展突然填不出密码」。
func (a *App) setListenAddr(addr string) {
	a.mu.Lock()
	if a.config != nil {
		a.config.ServiceAddr = addr
	}
	a.mu.Unlock()
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// macOS：WebKit 在显示器配置变化时可能死锁主线程，这里起看门狗负责检测与自救。
	if runtime.GOOS == "darwin" {
		uiwatchdog.Start(ctx, a.appDir)
	}
	// 系统托盘：与「关窗驻留」配套，最小化到 Dock/任务栏之外多一个常驻入口。
	tray.Start(a, tray.Icons{PNG: trayIconPNG, ICO: trayIconICO})
	// 新版本检查：延迟一次，不跟解锁/首屏抢时间。
	a.startUpdateCheck()
}

// IsVaultInitialized checks if a vault file already exists.
func (a *App) IsVaultInitialized() bool {
	_, err := os.Stat(a.vaultPath)
	return err == nil
}

// InitVault creates a new empty vault with the given master password.
func (a *App) InitVault(password string) error {
	if a.IsVaultInitialized() {
		return errors.New("vault already exists")
	}

	// 信封加密：随机 DEK 加密正文，主密码只负责包裹 DEK（详见 core/vaultkey.go）
	vk, err := core.NewVaultKey(password)
	if err != nil {
		return fmt.Errorf("创建密钥失败: %w", err)
	}

	emptyVault := core.NewEmptyVault()

	if err := core.SaveVault(a.vaultPath, vk, emptyVault); err != nil {
		return err
	}

	if raw, err := os.ReadFile(a.vaultPath); err == nil {
		for _, p := range a.syncMgr.GetProviders() {
			p.UploadVault(raw)
		}
	}

	a.mu.Lock()
	a.session++ // 新库 = 新会话，任何在途同步都必须作废
	a.activeKey = vk.DEK
	a.vaultKey = vk
	a.vault = emptyVault
	a.mu.Unlock()

	// 钥匙串存 DEK：生物识别时代替「密码派生」这一步（异步，见 storeKeyForBiometrics）
	a.storeKeyForBiometrics(vk.DEK)

	// Start local server for browser extension
	a.startLocalServer()
	return nil
}

// deriveKeyForExistingFile 按文件实际盐派生密钥（新文件读头，存量 legacy 用固定盐）。
// openVaultWithPassword 用主密码打开库文件，并把 v1/legacy 存量库升级到信封加密（v2）。
//
// 升级只需重建密钥槽：DEK 沿用原来的密码派生密钥，正文一个字节都不用重写，
// 所以升级是「毫秒级 + 无数据风险」的；升级前会先备份原文件。
func (a *App) openVaultWithPassword(blob []byte, password string) (*core.VaultKey, *core.Vault, error) {
	vk, err := core.OpenVaultKey(blob, password)
	if err != nil {
		return nil, nil, err
	}
	vault, err := core.VaultFromKey(vk, blob)
	if err != nil {
		return nil, nil, err
	}
	if vk.IsV2() {
		a.upgradeKDFIfNeeded(vk, vault, password)
		return vk, vault, nil
	}

	backup := fmt.Sprintf("%s.bak.v1-%d", a.vaultPath, time.Now().Unix())
	if werr := os.WriteFile(backup, blob, 0600); werr == nil {
		fmt.Printf("[Vault] 升级前已备份: %s\n", backup)
	}
	if uerr := vk.Upgrade(password); uerr != nil {
		return nil, nil, fmt.Errorf("升级加密格式失败: %w", uerr)
	}
	if serr := core.SaveVault(a.vaultPath, vk, vault); serr != nil {
		return nil, nil, fmt.Errorf("升级后落盘失败: %w", serr)
	}
	fmt.Printf("[Vault] 已升级为信封加密 v2（vid=%s）\n", vk.VaultID())
	return vk, vault, nil
}

// upgradeKDFIfNeeded 把「旧参数包裹的密码槽」就地升级到当前的 t=3 / 128 MiB。
//
// 只在手里有主密码时做（用主密码解锁、接入云端库），因为重新包裹需要它；
// Touch ID / 钥匙串解锁拿不到密码，留到下次手输密码时再升级。
//
// 升级前先备份原文件：新槽写坏时至少还能回到旧文件。
func (a *App) upgradeKDFIfNeeded(vk *core.VaultKey, vault *core.Vault, password string) {
	if vk == nil || !vk.IsV2() || vk.KDFUpToDate() {
		return
	}
	a.mu.RLock()
	path := a.vaultPath
	a.mu.RUnlock()

	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		backup := fmt.Sprintf("%s.bak.kdf-%d", path, time.Now().Unix())
		if werr := os.WriteFile(backup, raw, 0600); werr == nil {
			fmt.Printf("[Vault] 升级 KDF 参数前已备份: %s\n", backup)
		}
	}
	old := "旧参数"
	if slot := vk.Header.FindPasswordSlot(); slot != nil {
		old = slot.KDF
	}
	if err := vk.RefreshPasswordSlot(password); err != nil {
		fmt.Printf("[Vault] 升级 KDF 参数失败，继续用旧参数: %v\n", err)
		return
	}
	if err := core.SaveVault(path, vk, vault); err != nil {
		fmt.Printf("[Vault] 升级 KDF 参数后落盘失败（内存中已是新参数）: %v\n", err)
		return
	}
	fmt.Printf("[Vault] 密钥槽参数已升级: %s → %s\n", old, core.KDFName)
}

// UnlockVault attempts to decrypt the vault using the given master password.
func (a *App) UnlockVault(password string) error {
	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()

	blob, err := os.ReadFile(vaultPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		// 文件不存在：沿用旧语义，用 legacy 盐派生，得到空库
		vk := &core.VaultKey{DEK: core.DeriveKey(password, core.LegacySalt), Salt: core.LegacySalt}
		a.applyUnlocked(vk, core.NewEmptyVault())
		a.storeKeyForBiometrics(vk.DEK)
		a.startLocalServer()
		a.requestSync()
		return nil
	}

	vk, vault, err := a.openVaultWithPassword(blob, password)
	if err != nil {
		return errors.New("invalid password or corrupted vault")
	}
	a.applyUnlocked(vk, vault)
	a.storeKeyForBiometrics(vk.DEK)

	a.startLocalServer()
	a.requestSync()
	return nil
}

// UnlockWithRecoveryCode 用恢复码解锁（忘记主密码、或在新设备上接入已有库时使用）。
func (a *App) UnlockWithRecoveryCode(code string) error {
	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()

	blob, err := os.ReadFile(vaultPath)
	if err != nil {
		return errors.New("密码库文件不存在")
	}
	vk, matched, err := core.OpenVaultKeyWithSecret(blob, code)
	if err != nil {
		return err
	}
	if matched != core.SlotRecovery {
		return errors.New("这串是主密码而不是恢复码，请用主密码解锁")
	}
	vault, err := core.VaultFromKey(vk, blob)
	if err != nil {
		return errors.New("恢复码无法解密该密码库")
	}
	a.applyUnlocked(vk, vault)
	// 恢复码解锁不写钥匙串：恢复码属于应急凭据，不应当长期驻留系统
	a.startLocalServer()
	a.requestSync()
	return nil
}

// IsBiometricSupported checks if biometrics are available
func (a *App) IsBiometricSupported() bool {
	return core.IsBiometricSupported()
}

// UnlockWithBiometrics attempts to unlock the vault using Touch ID / Windows Hello
func (a *App) UnlockWithBiometrics() error {
	if !core.IsBiometricSupported() {
		return errors.New("biometrics not supported")
	}

	keyHex, err := keyring.Get(keyringService, keyringUser)
	if err != nil {
		return errors.New("no biometric key found, please unlock with password first")
	}

	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return errors.New("corrupted key in keyring")
	}

	// Prompt OS Biometric dialog
	err = core.AuthenticateBiometric("解锁 LocalPass 密码库")
	if err != nil {
		return err // User canceled or failed
	}

	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()

	blob, err := os.ReadFile(vaultPath)
	if err != nil {
		return errors.New("vault file not found")
	}
	vk, err := core.KeyFromBlob(blob, key)
	if err != nil {
		return errors.New("failed to read vault header")
	}
	vault, err := core.VaultFromKey(vk, blob)
	if err != nil {
		return errors.New("failed to decrypt vault with biometric key")
	}
	a.applyUnlocked(vk, vault)
	a.startLocalServer()

	// Trigger background sync down & merge
	a.requestSync()

	return nil
}

// IsUnlocked returns true if the vault is currently unlocked in memory.
func (a *App) IsUnlocked() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.activeKey != nil && a.vault != nil
}

// Lock clears the memory and stops the server
func (a *App) Lock() {
	a.server.Stop()
	a.mu.Lock()
	a.clearSecretsLocked()
	a.mu.Unlock()
}

// clearSecretsLocked 清零并丢弃内存里的密钥材料（调用方须持锁）。
// 只把指针置 nil 不够：DEK 还会留在堆上，锁定的意义就打折了。
func (a *App) clearSecretsLocked() {
	a.session++ // 锁定即换会话：正在下载的同步回来后不得再合并
	if a.vaultKey != nil {
		for i := range a.vaultKey.DEK {
			a.vaultKey.DEK[i] = 0
		}
	}
	for i := range a.activeKey {
		a.activeKey[i] = 0
	}
	a.activeKey = nil
	a.vaultKey = nil
	a.vault = nil
}

// GetPasswords returns the list of passwords if unlocked (excludes soft-deleted tombstones;
// recover them via GetDeletedItems + RestoreDeleted/RestoreVersion).
func (a *App) GetPasswords() ([]core.PasswordItem, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return nil, errors.New("vault is locked")
	}
	items := a.vault.VisibleItems()
	if items == nil {
		items = []core.PasswordItem{}
	}
	return items, nil
}

func getHost(rawURL string) string {
	return core.NormalizeHost(rawURL)
}

// AddPassword adds a new password item, or merges into the existing same-platform
// same-account entry with full history (never overwrites silently).
func (a *App) AddPassword(item core.PasswordItem) error {
	return a.addPasswordWithSource(item, core.SourceUI)
}

// addPasswordFromExtension is the LocalServer callback (source=extension).
func (a *App) addPasswordFromExtension(item core.PasswordItem) error {
	return a.addPasswordWithSource(item, core.SourceExtension)
}

// mergeIncoming 把外部输入合并进现存条目：空字段不清空旧值，全程留痕。
//
//   - Title/URL/Notes 保守合并（仅填空）：扩展自动保存常带页面标题/完整 URL，
//     直接覆盖会导致用户自定义标题来回跳变并刷出无意义版本。
//   - Username/Password/TOTPSecret/Tags 以非空输入为准（凭据以新为准）。
//   - IsFavorite 粘性置顶：只接受 true，忽略 false——扩展/导入载荷的零值 false
//     不能静默取消用户的收藏；取消收藏请走 UpdatePassword 显式全量更新。
func mergeIncoming(existing, incoming core.PasswordItem) core.PasswordItem {
	merged := existing
	if incoming.Title != "" && merged.Title == "" {
		merged.Title = incoming.Title
	}
	if incoming.Username != "" {
		merged.Username = incoming.Username
	}
	if incoming.Password != "" {
		merged.Password = incoming.Password
	}
	if incoming.TOTPSecret != "" {
		merged.TOTPSecret = incoming.TOTPSecret
	}
	if incoming.URL != "" && merged.URL == "" {
		merged.URL = incoming.URL
	}
	if incoming.Notes != "" && merged.Notes == "" {
		merged.Notes = incoming.Notes
	}
	if len(incoming.Tags) > 0 {
		merged.Tags = incoming.Tags
	}
	if incoming.IsFavorite {
		merged.IsFavorite = true
	}
	return merged
}

// reviveTombstoneLocked 把回收站里的同一凭据复活，并把新数据合并进去。
// 调用方须已持有写锁，并负责落盘。
//
// 先恢复再合并：ApplyUpdate 拒绝改写墓碑（"条目已删除，请先恢复后再编辑"），
// 而且恢复会留下一条「恢复」版本，合并再留一条「修改」版本，历史可查。
func (a *App) reviveTombstoneLocked(tomb *core.PasswordItem, incoming core.PasswordItem, source string, now int64) error {
	merged := mergeIncoming(*tomb, incoming)
	merged.DeletedAt = nil
	dev := a.deviceIDLocked()
	if err := a.vault.RestoreDeleted(tomb.ID, source, dev, now); err != nil {
		return err
	}
	if _, err := a.vault.ApplyUpdate(tomb.ID, merged, source, dev, now); err != nil {
		return err
	}
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Restore Password", merged.URL, "SUCCESS", "再次保存时从回收站复活")
	}
	return nil
}

// mergeableKey 同平台同账号是否可判重：仅 password 类型，且域名与用户名均非空。
// 两个“空网址空账号”条目绝不能合并（旧逻辑同样要求两者非空）。
func mergeableKey(itemType, rawURL, username string) (string, bool) {
	if itemType == "" {
		itemType = "password"
	}
	if itemType != "password" {
		return "", false
	}
	if core.NormalizeHost(rawURL) == "" || core.NormalizeUser(username) == "" {
		return "", false
	}
	return core.IdentityKey(itemType, rawURL, username), true
}

func (a *App) addPasswordWithSource(item core.PasswordItem, source string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}

	now := time.Now().UnixMilli()
	if item.CreatedAt == 0 {
		item.CreatedAt = now
	}
	if item.Type == "" {
		item.Type = "password"
	}
	item.IdentityKey = core.IdentityKey(item.Type, item.URL, item.Username)

	// 1. 同 ID → 按更新走（保留历史）；无差异则直接返回，不落盘不触发同步。
	if item.ID != "" {
		if existing := a.vault.FindItem(item.ID); existing != nil && existing.IsDeleted() {
			// 带着 ID 的保存（扩展更新已知条目）命中回收站里的同名条目 → 复活它。
			// 但如果全部项目里已经有一条同身份的活条目（历史遗留副本），
			// 直接复活会被「防重复」拦下并让扩展保存失败；这种情况交给第 2 步合并到活条目上。
			live := false
			if key, ok := mergeableKey(item.Type, item.URL, item.Username); ok {
				live = a.vault.FindMergeCandidate(key) != nil
			}
			if !live {
				if err := a.reviveTombstoneLocked(existing, item, source, now); err != nil {
					return err
				}
				return a.saveAndSyncLocked()
			}
		}
		if existing := a.vault.FindItem(item.ID); existing != nil && !existing.IsDeleted() {
			diffs, err := a.vault.ApplyUpdate(item.ID, item, source, a.deviceIDLocked(), now)
			if err != nil {
				return err
			}
			if len(diffs) == 0 {
				return nil
			}
			if a.auditMgr != nil {
				a.auditMgr.LogEvent("VAULT", "Update Password", item.URL, "SUCCESS", "")
			}
			return a.saveAndSyncLocked()
		}
	}

	// 2. 同平台同账号（域名+用户名）→ 合并到现存条目，全程留痕。
	//    仅 password 类型参与合并；passkey 每次新建（同一站点可有多个凭证）。
	if key, ok := mergeableKey(item.Type, item.URL, item.Username); ok {
		if existing := a.vault.FindMergeCandidate(key); existing != nil {
			merged := mergeIncoming(*existing, item)
			diffs, err := a.vault.ApplyUpdate(existing.ID, merged, source, a.deviceIDLocked(), now)
			if err != nil {
				return err
			}
			if len(diffs) == 0 {
				return nil
			}
			if a.auditMgr != nil {
				a.auditMgr.LogEvent("VAULT", "Merge Password", item.URL, "SUCCESS", "")
			}
			return a.saveAndSyncLocked()
		}
	}

	// 3. 回收站里有同平台同账号的墓碑 → 复活它，把新凭据合并进去。
	//    不这么做的话会同时存在「回收站里的旧条目」和「全部项目里的新条目」，
	//    用户看到的就是「刚删掉的条目又出现在全部项目里」。
	if key, ok := mergeableKey(item.Type, item.URL, item.Username); ok {
		if tomb := a.vault.FindDeletedCandidate(key); tomb != nil {
			if err := a.reviveTombstoneLocked(tomb, item, source, now); err != nil {
				return err
			}
			return a.saveAndSyncLocked()
		}
	}

	// 4. 全新条目。
	a.vault.ApplyCreate(item, source, a.deviceIDLocked(), now)
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Add Password", item.URL, "SUCCESS", "")
	}
	return a.saveAndSyncLocked()
}

// notifyVaultChanged 广播「库内容已变更」，让已打开的前端刷新列表，
// 而不必重启应用。浏览器扩展写入、云同步合并都走这里。
//
// 刻意用 goroutine 发送：本函数可能被持锁的写路径调用（saveAndSyncLocked），
// 而 EventsEmit 会跨线程调度到前端，不应在持锁状态下同步等待。
func (a *App) notifyVaultChanged(reason string) {
	ctx := a.ctx
	if ctx == nil {
		return
	}
	payload := map[string]interface{}{
		"reason": reason,
		"at":     time.Now().UnixMilli(),
	}
	go func() {
		defer func() { _ = recover() }() // 窗口已关闭等情况下静默失败
		wailsRuntime.EventsEmit(ctx, "vault:changed", payload)
	}()
}

// saveAndSyncLocked 落盘并按需触发后台同步。调用方须已持有写锁。
func (a *App) saveAndSyncLocked() error {
	err := core.SaveVault(a.vaultPath, a.vaultKey, a.vault)
	if err != nil {
		return err
	}

	// 任何落盘都意味着库内容变了：通知前端重载（前端自行去抖）。
	a.notifyVaultChanged("write")

	// Upload to cloud if auto mode is enabled (for any provider)
	providers := a.syncMgr.GetProviders()
	configs := a.getSyncConfigLocked()
	shouldSync := false
	for providerId := range providers {
		settings, ok := configs[providerId]
		if ok {
			if mode, ok := settings["syncMode"]; !ok || mode != "manual" {
				shouldSync = true
				break
			}
		}
	}
	if shouldSync {
		a.requestSync()
	} else if len(providers) > 0 {
		fmt.Println("[Sync] SyncMode=manual for all, 跳过自动上传。")
	}
	return nil
}

// getSyncConfigLocked 读取同步配置。调用方须已持有（读/写）锁。
func (a *App) getSyncConfigLocked() map[string]map[string]string {
	if a.config == nil {
		return nil
	}
	return a.config.MultiSync
}

// decryptFailureReason 说明「云端那份库为什么解不开」。
//
// 这三种原因的处理方式完全不同，以前统一报「派生盐不同」，用户照着改只会越改越乱：
//   - 本机仍是 v1、云端已 v2：用主密码解锁一次本机即可升级（Touch ID 解锁不会升级）；
//   - 云端是另一份库：要在「云端同步」页用云端凭据接入，而不是改本机密码；
//   - 文件头损坏：只能从其它设备重传。
func decryptFailureReason(blob []byte, localIsV2 bool) string {
	hdr, _, err := core.PeekEnvelopeHeader(blob)
	if err != nil {
		return "云端文件头已损坏（可能上传中断）。请用其它设备重新上传一份完好的密码库"
	}
	if hdr == nil || hdr.HeaderVersion < core.EnvelopeHeaderVersionV2 {
		if localIsV2 {
			return "云端仍是旧格式（v1），本机已是新版格式（v2），两者的盐/密钥不同。请把同一份密码库文件复制到本机后再同步"
		}
		return "本机与云端都是旧格式（v1），但派生盐不同。请把同一份密码库文件复制到本机后再同步"
	}
	if !localIsV2 {
		return "云端已是新版加密格式（v2），本机仍是旧格式（v1）。请用主密码重新解锁本机完成升级（Touch ID 解锁不会触发升级），然后再同步"
	}
	return "云端是另一份密码库（密钥不同）。请先在「云端同步」页用云端的主密码或恢复码接入，或确认两台设备用的是同一份库"
}

// TriggerManualSync handles the pull-merge-push flow for all providers.
//
// 并发安全：网络下载/解密不持锁（避免阻塞前台写入）；合并+落盘持写锁，
// 与前台 Apply* 串行；推送用已落盘字节，不持锁。
// 整条链路由 syncMu 串行化，后台触发请走 requestSync（会合并连续请求）。
func (a *App) TriggerManualSync() error {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	// 手动/周期同步会带上最新状态，之前积压的后台请求无需再补跑。
	a.syncPending.Store(0)
	return a.triggerSync()
}

func (a *App) triggerSync() error {
	a.mu.RLock()
	// 必须复制：Lock() 会原地把 DEK 字节清零，只复制切片头会拿到一串 0，
	// 表现为「云端文件解不开」，把真实的「同步途中被锁定」误报成数据损坏。
	key := append([]byte(nil), a.activeKey...)
	isV2 := a.vaultKey != nil && a.vaultKey.IsV2()
	session := a.session
	unlocked := len(key) > 0 && a.vault != nil
	a.mu.RUnlock()
	if !unlocked {
		return errors.New("密码库已锁定，请先解锁后再同步")
	}

	if a.syncMgr == nil {
		return errors.New("sync manager not initialized")
	}

	providers := a.syncMgr.GetProviders()
	if len(providers) == 0 {
		return errors.New("尚未配置可用的云端同步（请先在「云端同步」页填写 WebDAV 信息）")
	}

	fmt.Println("[Sync] Starting pull-and-merge sync for multiple providers...")

	// 1. Download and decrypt from all providers sequentially (no vault lock held)
	var remotes []*core.Vault
	var remoteHeaders []*core.EnvelopeHeader
	var problems []string
	pushBlocked := map[string]string{} // provider → 原因：下载失败的不推送，否则会用本机库覆盖云端
	for name, p := range providers {
		remoteRaw, err := p.DownloadVault()
		if err != nil {
			if errors.Is(err, core.ErrRemoteFileNotFound) {
				fmt.Printf("[Sync] First time sync for %s, will push later\n", name)
				continue
			}
			fmt.Printf("[Sync] Download failed for %s: %v\n", name, err)
			pushBlocked[name] = err.Error()
			problems = append(problems, fmt.Sprintf("%s 下载失败：%v", name, err))
			continue
		}

		remoteVault, err := core.LoadVaultFromData(remoteRaw, key)
		if err != nil {
			reason := decryptFailureReason(remoteRaw, isV2)
			fmt.Printf("[Sync] Failed to decrypt remote vault for %s: %v（%s）\n", name, err, reason)
			// 解不开就不许推：此时的「本机库」与云端不是同一份，推上去就是覆盖别人的数据。
			pushBlocked[name] = reason
			problems = append(problems, fmt.Sprintf("%s 云端数据无法解密：%s", name, reason))
			continue
		}

		remotes = append(remotes, remoteVault)
		// 只有用本机 DEK 解开的那份库，其密钥槽才属于同一个 DEK，才敢采纳。
		// 若在解密前收集，别的库（不同 DEK）的新槽会被误并入，导致主密码解出错误密钥。
		if hdr, _, herr := core.PeekEnvelopeHeader(remoteRaw); herr == nil && hdr != nil {
			remoteHeaders = append(remoteHeaders, hdr)
		}
	}

	// 2. Merge and save locally (serialized with foreground writes)
	a.mu.Lock()
	// 会话已变（同步途中被锁定，或锁定后打开了另一份库）：这次拉到的数据属于旧会话，
	// 合并进来会把两份库混在一起。直接放弃，下一次同步会重新来过。
	if a.session != session {
		a.mu.Unlock()
		return errors.New("同步过程中密码库被锁定或切换，本次同步已取消（数据未改动）")
	}
	if a.activeKey == nil || a.vault == nil {
		a.mu.Unlock()
		return errors.New("vault was locked during sync")
	}
	now := time.Now().UnixMilli()
	dev := a.deviceIDLocked()
	for _, remoteVault := range remotes {
		a.vault = core.MergeVaults(a.vault, remoteVault, dev, now)
	}
	// 采纳别处产生的新密钥槽（改密 / 新增恢复码），否则本机落盘会把旧槽推回去
	if a.vaultKey != nil {
		for _, hdr := range remoteHeaders {
			if a.vaultKey.MergeSlots(hdr) {
				a.activeKey = a.vaultKey.DEK
				fmt.Println("[Sync] 已采纳云端更新的密钥槽")
			}
		}
	}
	saveErr := core.SaveVault(a.vaultPath, a.vaultKey, a.vault)
	var raw []byte
	var readErr error
	if saveErr == nil {
		raw, readErr = os.ReadFile(a.vaultPath)
	}
	a.mu.Unlock()
	if saveErr != nil {
		return fmt.Errorf("failed to save merged vault: %w", saveErr)
	}
	// 落盘成功但读不回来：以前这里吞掉错误，界面照样报「同步完成」，
	// 实际一个字节都没上传 —— 必须显式报出来。
	if readErr != nil {
		return fmt.Errorf("合并结果已保存，但读取待上传数据失败：%w", readErr)
	}

	// 远端可能带来新条目/新版本，通知前端刷新（与前台写入同一个事件）。
	a.notifyVaultChanged("sync")

	// 3. Push to all providers (no vault lock held)
	if raw != nil {
		for name, p := range providers {
			if reason, bad := pushBlocked[name]; bad {
				fmt.Printf("[Sync] Skip push for %s（下载未成功：%s）\n", name, reason)
				problems = append(problems, fmt.Sprintf("%s 未上传（%s）", name, reason))
				continue
			}
			if err := p.UploadVault(raw); err != nil {
				fmt.Printf("[Sync] Push failed for %s: %v\n", name, err)
				problems = append(problems, fmt.Sprintf("%s 上传失败：%v", name, err))
			} else {
				fmt.Printf("[Sync] Push success for %s\n", name)
			}
		}
	}

	// 之前只把错误打进日志，界面永远显示「同步完成」，用户看不到真实原因。
	if len(problems) > 0 {
		return fmt.Errorf("同步未完成：%s", strings.Join(problems, "；"))
	}
	return nil
}

func (a *App) DeletePassword(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}

	// 软删除：墓碑 + 快照，靠历史回放恢复，不物理删除。
	if err := a.vault.ApplyDelete(id, core.SourceUI, a.deviceIDLocked(), time.Now().UnixMilli()); err != nil {
		return err
	}

	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Delete Password", id, "SUCCESS", "")
	}
	return a.saveAndSyncLocked()
}

// HardDeletePassword permanently deletes a password item INCLUDING its history.
// 常规删除请用 DeletePassword（可恢复）；此方法仅用于用户明确的彻底清除。
func (a *App) HardDeletePassword(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}

	if err := a.vault.ApplyPurge(id, core.SourceUI, a.deviceIDLocked(), time.Now().UnixMilli()); err != nil {
		return err
	}

	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Hard Delete Password", id, "SUCCESS", "")
	}
	return a.saveAndSyncLocked()
}

// PurgeLegacyPhantoms 一次性清理 v1 迁移留下的「占位墓碑」（没有内容、也恢复不了）。
//
// 返回清掉的条数。回收站里这类记录往往是一批（v1 时代删过多少就有多少），
// 逐条「彻底删除」太麻烦，故提供批量入口。没有命中时是 no-op，不落盘。
func (a *App) PurgeLegacyPhantoms() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return 0, errors.New("vault is locked")
	}

	n := a.vault.PurgeLegacyPhantoms(core.SourceUI, a.deviceIDLocked(), time.Now().UnixMilli())
	if n == 0 {
		return 0, nil
	}

	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Purge Legacy Phantoms", fmt.Sprintf("%d 条", n), "SUCCESS", "")
	}
	return n, a.saveAndSyncLocked()
}

// RestorePassword restores a soft-deleted item (replay-based recovery).
func (a *App) RestorePassword(id string) error {
	return a.RestoreDeleted(id)
}

// ---- 历史记录与重放恢复 API（误操作覆盖/删除找回） ----

// ItemHistoryResult GetItemHistory 的返回体（Wails 仅支持单值 + error，故包一层）。
type ItemHistoryResult struct {
	Total    int                `json:"total"`
	Versions []core.ItemVersion `json:"versions"`
}

// VaultMeta 密码库元信息（含版本标识）。
type VaultMeta struct {
	SchemaVersion int   `json:"schemaVersion"`
	ItemCount     int   `json:"itemCount"`
	DeletedCount  int   `json:"deletedCount"`
	OpLogCount    int   `json:"opLogCount"`
	VersionCount  int   `json:"versionCount"`
	SizeBytes     int64 `json:"sizeBytes"`
}

// GetVaultMeta returns schema version + counts for diagnostics.
func (a *App) GetVaultMeta() (VaultMeta, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return VaultMeta{}, errors.New("vault is locked")
	}
	meta := VaultMeta{SchemaVersion: a.vault.SchemaVersion}
	var vers int
	for _, it := range a.vault.Items {
		if it.IsDeleted() {
			meta.DeletedCount++
		} else {
			meta.ItemCount++
		}
		vers += len(it.Versions)
	}
	meta.VersionCount = vers
	meta.OpLogCount = len(a.vault.OpLog)
	if fi, err := os.Stat(a.vaultPath); err == nil {
		meta.SizeBytes = fi.Size()
	}
	return meta, nil
}

// GetItemHistory returns the version chain of an item, newest first (paged).
func (a *App) GetItemHistory(id string, offset, limit int) (ItemHistoryResult, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return ItemHistoryResult{}, errors.New("vault is locked")
	}
	vers, total, err := a.vault.GetHistory(id, offset, limit)
	if err != nil {
		return ItemHistoryResult{}, err
	}
	if vers == nil {
		vers = []core.ItemVersion{}
	}
	return ItemHistoryResult{Total: total, Versions: vers}, nil
}

// PreviewVersion previews an item's data at a given version without modifying current state.
func (a *App) PreviewVersion(id string, ver int64) (*core.PasswordItem, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return nil, errors.New("vault is locked")
	}
	return a.vault.PreviewVersion(id, ver)
}

// RestoreVersion rolls an item back to a historical version (appends a new
// version, never rewrites history). Use after accidental overwrite.
func (a *App) RestoreVersion(id string, ver int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}
	if err := a.vault.RestoreVersion(id, ver, core.SourceRollback, a.deviceIDLocked(), time.Now().UnixMilli()); err != nil {
		return err
	}
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Rollback Password", id, "SUCCESS", "")
	}
	return a.saveAndSyncLocked()
}

// RestoreDeleted restores a soft-deleted item.
func (a *App) RestoreDeleted(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}
	if err := a.vault.RestoreDeleted(id, core.SourceUI, a.deviceIDLocked(), time.Now().UnixMilli()); err != nil {
		return err
	}
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Restore Password", id, "SUCCESS", "")
	}
	return a.saveAndSyncLocked()
}

// GetDeletedItems lists soft-deleted tombstones available for replay recovery.
func (a *App) GetDeletedItems() ([]core.PasswordItem, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return nil, errors.New("vault is locked")
	}
	items := a.vault.DeletedItems()
	if items == nil {
		items = []core.PasswordItem{}
	}
	return items, nil
}

// LibrarySnapshot 列表页需要的两份数据，来自同一把读锁、同一份库。
type LibrarySnapshot struct {
	Items   []core.PasswordItem `json:"items"`
	Deleted []core.PasswordItem `json:"deleted"`
	// TwinIDs 回收站里这些条目，在「全部项目」中还存在一条相同站点+账号的条目。
	// 老版本删除后又被自动保存/同步回来会留下这种副本，界面据此给出提示。
	TwinIDs []string `json:"twinIds"`
	// PhantomIDs 回收站里属于 v1 迁移「占位墓碑」的条目（无内容、不可恢复）。
	// 界面据此显示「清理占位记录」入口与可清理条数。
	PhantomIDs []string `json:"phantomIds"`
}

// GetLibrary 一次性取出「全部项目 + 回收站」。
//
// 界面必须用它而不是分别调 GetPasswords / GetDeletedItems：两次调用中间
// 可能插进一次删除、恢复或同步合并，于是同一条目既出现在全部项目里、
// 又躺在回收站里。切回列表页时也不会再重载，这种自相矛盾的快照就一直挂着。
func (a *App) GetLibrary() (LibrarySnapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return LibrarySnapshot{}, errors.New("vault is locked")
	}
	items := a.vault.VisibleItems()
	deleted := a.vault.DeletedItems()
	if items == nil {
		items = []core.PasswordItem{}
	}
	if deleted == nil {
		deleted = []core.PasswordItem{}
	}

	// 找出「回收站里有、全部项目里也有一条相同身份」的条目（历史遗留副本）。
	liveIdentity := make(map[string]bool, len(items))
	for i := range items {
		if k := core.IdentityKey(items[i].Type, items[i].URL, items[i].Username); k != "" {
			liveIdentity[k] = true
		}
	}
	twins := make([]string, 0)
	for i := range deleted {
		k := core.IdentityKey(deleted[i].Type, deleted[i].URL, deleted[i].Username)
		if k != "" && liveIdentity[k] {
			twins = append(twins, deleted[i].ID)
		}
	}

	// v1 迁移的占位墓碑：没有内容、也恢复不了，界面单独给一个批量清理入口。
	phantoms := make([]string, 0)
	for i := range deleted {
		if core.IsLegacyPhantom(deleted[i]) {
			phantoms = append(phantoms, deleted[i].ID)
		}
	}

	return LibrarySnapshot{Items: items, Deleted: deleted, TwinIDs: twins, PhantomIDs: phantoms}, nil
}

// GetOpLog returns the operation log, optionally filtered by item and time.
func (a *App) GetOpLog(itemID string, since int64, limit int) ([]core.Operation, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeKey == nil || a.vault == nil {
		return nil, errors.New("vault is locked")
	}
	return a.vault.GetOpLog(itemID, since, limit), nil
}

// ClearClipboard clears the system clipboard for security
func (a *App) ClearClipboard() {
	wailsRuntime.ClipboardSetText(a.ctx, "")
}

// UpdatePassword updates an existing password item (every field change is versioned).
// 无字段差异时为 no-op，直接返回，不落盘不触发同步。
func (a *App) UpdatePassword(item core.PasswordItem) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return errors.New("vault is locked")
	}

	diffs, err := a.vault.ApplyUpdate(item.ID, item, core.SourceUI, a.deviceIDLocked(), time.Now().UnixMilli())
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		return nil
	}

	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Update Password", item.URL, "SUCCESS", "")
	}

	return a.saveAndSyncLocked()
}

// ConfigWebDAV 保留为兼容旧调用的入口：内部直接走 UpdateSyncConfig，
// 以免出现「两套 WebDAV 实现、写到云端不同文件名」的分裂行为。
func (a *App) ConfigWebDAV(url, username, password string) error {
	return a.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": url,
		"username": username,
		"password": password,
	})
}

// ImportCSV parses a browser-exported CSV string and imports it with
// same-platform same-account dedup (domain+username): colliding entries are
// merged into the existing item WITH history instead of creating duplicates.
func (a *App) ImportCSV(csvContent string) (*core.CSVImportResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeKey == nil || a.vault == nil {
		return nil, errors.New("vault is locked")
	}

	items, result, err := core.ParseCSVPasswords(csvContent)
	if err != nil {
		return nil, err
	}

	now := time.Now().UnixMilli()
	dirty := false
	for _, item := range items {
		item.Type = "password"
		if item.CreatedAt == 0 {
			item.CreatedAt = now
		}
		if key, ok := mergeableKey(item.Type, item.URL, item.Username); ok {
			if existing := a.vault.FindMergeCandidate(key); existing != nil {
				merged := mergeIncoming(*existing, item)
				diffs, uerr := a.vault.ApplyUpdate(existing.ID, merged, core.SourceImport, a.deviceIDLocked(), now)
				if uerr != nil {
					result.Skipped++
					result.Errors = append(result.Errors, fmt.Sprintf("合并 %s 失败: %v", item.Username, uerr))
					result.Imported--
					continue
				}
				if len(diffs) > 0 {
					dirty = true
				}
				continue
			}
			// 同一条凭据还在回收站里 → 复活它，别造副本（否则会同时出现在两个列表）
			if tomb := a.vault.FindDeletedCandidate(key); tomb != nil {
				if rerr := a.reviveTombstoneLocked(tomb, item, core.SourceImport, now); rerr != nil {
					result.Skipped++
					result.Errors = append(result.Errors, fmt.Sprintf("恢复 %s 失败: %v", item.Username, rerr))
					result.Imported--
					continue
				}
				dirty = true
				continue
			}
		}
		a.vault.ApplyCreate(item, core.SourceImport, a.deviceIDLocked(), now)
		dirty = true
	}
	if !dirty {
		return result, nil
	}
	if saveErr := a.saveAndSyncLocked(); saveErr != nil {
		return nil, saveErr
	}

	return result, nil
}

// ImportArchive parses a base64-encoded zip or 7z archive, extracts the first CSV file found (optionally decrypting it),
// and imports all valid passwords into the vault.
func (a *App) ImportArchive(fileName string, base64Data string, password string) (*core.CSVImportResult, error) {
	a.mu.RLock()
	unlocked := a.activeKey != nil && a.vault != nil
	a.mu.RUnlock()
	if !unlocked {
		return nil, errors.New("vault is locked")
	}

	// Remove data URI scheme prefix if present
	if idx := strings.Index(base64Data, ","); idx != -1 {
		base64Data = base64Data[idx+1:]
	}

	data, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return nil, errors.New("failed to decode base64 data: " + err.Error())
	}

	var csvContent string
	lowerName := strings.ToLower(fileName)

	if strings.HasSuffix(lowerName, ".zip") {
		csvContent, err = extractCSVFromZIP(data, password)
	} else if strings.HasSuffix(lowerName, ".7z") {
		csvContent, err = extractCSVFrom7Z(data, password)
	} else {
		return nil, errors.New("unsupported archive format")
	}

	if err != nil {
		return nil, errors.New("failed to extract CSV: " + err.Error())
	}

	return a.ImportCSV(csvContent)
}

func extractCSVFromZIP(data []byte, password string) (string, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	for _, f := range reader.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			if f.IsEncrypted() {
				f.SetPassword(password)
			}
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			content, err := io.ReadAll(rc)
			if err != nil {
				return "", err
			}
			return string(content), nil
		}
	}
	return "", fmt.Errorf("no .csv file found in the zip archive")
}

func extractCSVFrom7Z(data []byte, password string) (string, error) {
	reader, err := sevenzip.NewReaderWithPassword(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return "", err
	}
	for _, f := range reader.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			content, err := io.ReadAll(rc)
			if err != nil {
				return "", err
			}
			return string(content), nil
		}
	}
	return "", fmt.Errorf("no .csv file found in the 7z archive")
}

// VaultInfo holds metadata about the local vault file.
type VaultInfo struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	SizeHuman string `json:"sizeHuman"`
	Exists    bool   `json:"exists"`
}

// GetFavicon 根据条目里的网址取站点图标，返回可直接用于 <img src> 的 data URI。
// 取不到返回空串，由前端回退到首字母色块。结果按主机名缓存到 ~/.localpass/favicons，
// 只直连目标站点，不经过任何第三方图标服务。
func (a *App) GetFavicon(rawURL string) string {
	if a.favicons == nil {
		return ""
	}
	return a.favicons.Get(rawURL)
}

// ClearFaviconCache 清空图标缓存，下次展示时重新向站点取图。
func (a *App) ClearFaviconCache() {
	if a.favicons != nil {
		a.favicons.Clear()
	}
}

// GetVaultInfo returns the path and file size of the encrypted vault on disk.
func (a *App) GetVaultInfo() VaultInfo {
	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()
	info := VaultInfo{Path: vaultPath}
	fi, err := os.Stat(vaultPath)
	if err == nil {
		info.Exists = true
		info.SizeBytes = fi.Size()
		info.SizeHuman = humanSize(fi.Size())
	}
	return info
}

// RevealInFinder opens the parent directory of the vault file in the system
// file manager (Finder on macOS, Explorer on Windows).
func (a *App) RevealInFinder() error {
	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()
	dir := filepath.Dir(vaultPath)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		// -R selects (highlights) the specific file
		cmd = exec.Command("open", "-R", vaultPath)
	case "windows":
		cmd = exec.Command("explorer", "/select,", vaultPath)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

func humanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// GetAutoLockMinutes returns the user's preference for auto-lock timeout.
// 0 means never lock.
func (a *App) GetAutoLockMinutes() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config.AutoLockMinutes
}

// SetAutoLockMinutes updates the preference and saves it to disk.
func (a *App) SetAutoLockMinutes(minutes int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.AutoLockMinutes = minutes
	return core.SaveConfig(a.configPath, a.config)
}

// GetEnableBiometrics returns the user's preference for biometric unlock.
func (a *App) GetEnableBiometrics() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config.EnableBiometrics
}

// SetEnableBiometrics updates the preference and saves it to disk.
func (a *App) SetEnableBiometrics(enable bool) error {
	a.mu.Lock()
	a.config.EnableBiometrics = enable
	key := append([]byte(nil), a.activeKey...)
	err := core.SaveConfig(a.configPath, a.config)
	a.mu.Unlock()
	if err != nil {
		return err
	}
	// 开启时要把当前密钥补进钥匙串，否则下一次 Touch ID 会找不到密钥
	if enable {
		a.storeKeyForBiometrics(key)
	}
	return nil
}

// ExportCSV returns all passwords in standard CSV format as a string.
// The frontend can trigger a file download with this content.
func (a *App) ExportCSV(password string) (string, error) {
	a.mu.RLock()
	if a.activeKey == nil || a.vault == nil {
		a.mu.RUnlock()
		return "", errors.New("vault is locked")
	}

	// 校验主密码：直接拿密钥槽验证，不用再派生后比对密钥
	ok := a.vaultKey != nil && a.vaultKey.VerifyPassword(password)
	var items []core.PasswordItem
	if ok {
		// Write data (live items only; tombstones recoverable via history APIs)
		items = a.vault.VisibleItems()
	}
	a.mu.RUnlock()
	if !ok {
		return "", errors.New("密码错误")
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	// Write header
	header := []string{"title", "url", "username", "password", "notes", "isFavorite"}
	if err := writer.Write(header); err != nil {
		return "", err
	}

	// Write data (live items only; tombstones recoverable via history APIs)
	for _, item := range items {
		favStr := "false"
		if item.IsFavorite {
			favStr = "true"
		}
		row := []string{item.Title, item.URL, item.Username, item.Password, item.Notes, favStr}
		if err := writer.Write(row); err != nil {
			return "", err
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", err
	}

	return buf.String(), nil
}

// GenerateTOTP takes a base32 TOTP secret and returns the current 6-digit code.
func (a *App) GenerateTOTP(secret string) (string, error) {
	if secret == "" {
		return "", nil
	}
	return core.GenerateTOTP(secret)
}

// SelectAndReadImage opens a native file picker, reads the image, and returns a Base64 Data URL.
func (a *App) SelectAndReadImage() (string, error) {
	if !a.IsUnlocked() {
		return "", errors.New("vault is locked")
	}

	filepath, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "选择二维码图片",
		Filters: []wailsRuntime.FileFilter{
			{
				DisplayName: "图片文件 (*.png, *.jpg, *.jpeg, *.gif)",
				Pattern:     "*.png;*.jpg;*.jpeg;*.gif",
			},
		},
	})
	if err != nil {
		return "", err
	}
	if filepath == "" {
		return "", nil // User cancelled
	}

	data, err := os.ReadFile(filepath)
	if err != nil {
		return "", errors.New("无法读取文件: " + err.Error())
	}

	mimeType := http.DetectContentType(data)
	encoded := base64.StdEncoding.EncodeToString(data)

	return fmt.Sprintf("data:%s;base64,%s", mimeType, encoded), nil
}

// GeneratePasskey generates a new WebAuthn compatible Passkey for the given relying party (domain) and username.
func (a *App) GeneratePasskey(rpId, userName string) (*core.PasskeyData, error) {
	if !a.IsUnlocked() {
		return nil, errors.New("vault is locked")
	}
	return core.GeneratePasskey(rpId, userName)
}

// UpdateSyncConfig 保存云端同步配置，并当场验证一次连接。
//
// 为什么要在保存时验证：以前只写配置、不连服务器，凭据填错（坚果云用登录密码而不是
// 应用密码）也照样保存成功，界面显示「已连接」，直到点同步才失败，而且错误只进了日志。
// 现在：认证失败直接返回可读错误；云端还没有文件时顺手把本机密文推上去，避免
// 一直看到「未能读取云端文件」。
func (a *App) UpdateSyncConfig(provider string, settings map[string]string) error {
	// 改配置与同步互斥：否则「保存时验证+首次上传」会和一轮在跑的同步交叉写同一个文件。
	a.syncMu.Lock()
	defer a.syncMu.Unlock()

	// 先记下旧配置，验证失败时用它回滚（必须在 UpdateConfig 覆盖之前取）
	a.mu.RLock()
	prev := a.config.MultiSync[provider]
	a.mu.RUnlock()

	if len(settings) == 0 {
		if err := a.syncMgr.UpdateConfig(provider, settings); err != nil {
			return err
		}
		return nil // 移除配置
	}

	// 先把地址规范化再落盘：坚果云的 /dav/ 根目录不可写，Authorize 会自动补一层
	// LocalPass/ 子目录。存进去的必须是真正生效的地址，否则界面显示的和实际使用的
	// 不一致，用户会对着一个「看起来没问题」的地址反复排查。
	if provider == "webdav" {
		probe := &core.ProviderWebDAV{}
		if err := probe.Authorize(settings); err != nil {
			return err
		}
		if real := probe.Endpoint(); real != "" && real != settings["endpoint"] {
			fixed := make(map[string]string, len(settings))
			for k, v := range settings {
				fixed[k] = v
			}
			fixed["endpoint"] = real
			settings = fixed
		}
	}

	if err := a.syncMgr.UpdateConfig(provider, settings); err != nil {
		return err
	}

	rollback := func() {
		_ = a.syncMgr.UpdateConfig(provider, prev)
	}

	p, ok := a.syncMgr.GetProviders()[provider]
	if !ok {
		rollback()
		return errors.New("配置未生效：地址、用户名、密码需要全部填写")
	}

	if _, err := p.GetUserInfo(); err != nil {
		// 目录尚不存在不算配置错误：上传时会逐级 MKCOL 建出来
		if !errors.Is(err, core.ErrRemoteFileNotFound) {
			rollback()
			return err
		}
	}

	info, err := p.GetFileInfo()
	if err == nil && info != nil {
		return nil // 云端已有文件，交给正常的拉取-合并-推送
	}
	if err != nil && !errors.Is(err, core.ErrRemoteFileNotFound) {
		rollback()
		return err
	}

	// 云端还没有密码库：把本地已加密的库推上去完成首次上传
	a.mu.RLock()
	vaultPath := a.vaultPath
	a.mu.RUnlock()
	blob, rerr := os.ReadFile(vaultPath)
	if rerr != nil {
		return fmt.Errorf("读取本地密码库失败：%w", rerr)
	}
	if len(blob) == 0 {
		return errors.New("本地密码库为空，无法完成首次上传")
	}
	if uerr := p.UploadVault(blob); uerr != nil {
		rollback()
		return uerr
	}
	fmt.Printf("[Sync] 已在 %s 完成首次上传\n", provider)
	return nil
}

// GetSyncConfig returns the current cloud sync configuration
func (a *App) GetSyncConfig() map[string]map[string]string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.getSyncConfigLocked()
}

// GetRemoteFileInfo fetches the cloud file information
func (a *App) GetRemoteFileInfo(provider string) (*core.RemoteFileInfo, error) {
	providers := a.syncMgr.GetProviders()
	p, ok := providers[provider]
	if !ok || p == nil {
		return nil, errors.New("provider not connected")
	}
	return p.GetFileInfo()
}

// GetRemoteUserInfo fetches the logged in user info (if supported)
func (a *App) GetRemoteUserInfo(provider string) (string, error) {
	providers := a.syncMgr.GetProviders()
	p, ok := providers[provider]
	if !ok || p == nil {
		return "", errors.New("provider not connected")
	}
	return p.GetUserInfo()
}

//go:embed browser-extension/*
var extensionFS embed.FS

// DetectBrowsers returns a list of installed browsers on the current system
func (a *App) DetectBrowsers() []string {
	browsers := []string{}
	home, _ := os.UserHomeDir()

	if _, err := os.Stat(filepath.Join(home, "Library", "Application Support", "Google", "Chrome")); err == nil {
		browsers = append(browsers, "Chrome")
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Application Support", "Microsoft Edge")); err == nil {
		browsers = append(browsers, "Edge")
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Application Support", "BraveSoftware", "Brave-Browser")); err == nil {
		browsers = append(browsers, "Brave")
	}
	// For Windows
	if runtime.GOOS == "windows" {
		localAppData := os.Getenv("LOCALAPPDATA")
		if _, err := os.Stat(filepath.Join(localAppData, "Google", "Chrome")); err == nil {
			browsers = append(browsers, "Chrome")
		}
		if _, err := os.Stat(filepath.Join(localAppData, "Microsoft", "Edge")); err == nil {
			browsers = append(browsers, "Edge")
		}
	}

	return browsers
}

// writeExtensionFiles 把内嵌的扩展目录递归写到 destDir。
//
// 必须递归：图标放在 icons/ 子目录里，早先只遍历顶层条目，
// 目录 entry 的 ReadFile 会失败被 continue 掉，导出后扩展等于没有图标。
func writeExtensionFiles(destDir string) error {
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}
	return fs.WalkDir(extensionFS, "browser-extension", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel("browser-extension", p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := extensionFS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}

// ExportExtension copies the embedded extension files to the Downloads folder and opens it
func (a *App) ExportExtension() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	destDir := filepath.Join(home, "Downloads", "LocalPass-Extension")

	if err := writeExtensionFiles(destDir); err != nil {
		return "", err
	}

	if runtime.GOOS == "darwin" {
		exec.Command("open", destDir).Start()
	} else if runtime.GOOS == "windows" {
		exec.Command("explorer", destDir).Start()
	}

	return destDir, nil
}

// GetAuditLogs returns the current audit logs
func (a *App) GetAuditLogs() []core.AuditLog {
	return a.auditMgr.GetLogs()
}

// ClearAuditLogs clears all audit logs
func (a *App) ClearAuditLogs() error {
	return a.auditMgr.ClearLogs()
}

// GetEnableAuditLog returns the current setting
func (a *App) GetEnableAuditLog() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config.EnableAuditLog
}

// SetEnableAuditLog updates the setting
func (a *App) SetEnableAuditLog(enable bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.EnableAuditLog = enable
	return core.SaveConfig(a.configPath, a.config)
}

// GetVaultPath returns the current vault path
func (a *App) GetVaultPath() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.vaultPath
}

// SelectVaultDirectory opens a dialog to select a directory for the vault
func (a *App) SelectVaultDirectory() (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "选择密码库存储目录",
	})
}

// SetVaultPath changes the location of the vault.
// If moveData is true, it moves the existing vault file to the new location.
// If moveData is false, it copies the existing vault file to the new location (leaving a backup).
func (a *App) SetVaultPath(newDir string, moveData bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	newPath := filepath.Join(newDir, "vault.dat")
	if newPath == a.vaultPath {
		return errors.New("the new path is the same as the current path")
	}

	// Make sure the new directory exists (0700: vault dir must not be world-readable)
	err := os.MkdirAll(newDir, 0700)
	if err != nil {
		return fmt.Errorf("failed to create directory: %v", err)
	}

	// Check if old file exists
	if _, err := os.Stat(a.vaultPath); err == nil {
		// Copy data to new file (0600: same as SaveVault)
		input, err := os.ReadFile(a.vaultPath)
		if err != nil {
			return fmt.Errorf("failed to read current vault: %v", err)
		}

		err = os.WriteFile(newPath, input, 0600)
		if err != nil {
			return fmt.Errorf("failed to write to new location: %v", err)
		}

		// If moveData is true, delete the old file
		if moveData {
			os.Remove(a.vaultPath)
		}
	} else if a.vault != nil {
		// Vault is in memory but not saved? Save it.
		core.SaveVault(newPath, a.vaultKey, a.vault)
	}

	a.vaultPath = newPath
	a.config.VaultPath = newPath
	a.syncMgr.UpdateVaultPath(newPath)

	err = core.SaveConfig(a.configPath, a.config)
	return err
}

// ---- 后台运行 / 服务模式 ----

// ServiceStatus 后台服务与驻留状态快照，供设置页展示。
type ServiceStatus struct {
	Running          bool   `json:"running"`       // 当前进程内本地服务是否在监听
	Addr             string `json:"addr"`          // 监听地址
	Requests         int64  `json:"requests"`      // 累计请求数
	LastRequestAt    int64  `json:"lastRequestAt"` // 最近一次请求（UnixMilli，0=无）
	UptimeSeconds    int64  `json:"uptimeSeconds"`
	Unlocked         bool   `json:"unlocked"`
	KeepInBackground bool   `json:"keepInBackground"`
	AutoStart        bool   `json:"autoStart"`
	AutoStartSupport bool   `json:"autoStartSupport"`
	PID              int    `json:"pid"`         // 当前 GUI 进程
	ServicePID       int    `json:"servicePid"`  // 独立服务模式进程（0=未运行）
	ServiceAddr      string `json:"serviceAddr"` // 独立服务进程监听的地址
	Executable       string `json:"executable"`
}

// storeKeyForBiometrics 把 DEK 写入系统钥匙串，供 Touch ID / Windows Hello 使用。
//
// 两个刻意的设计：
//  1. 只在用户开启生物识别时才写 —— 没开启就不该把密钥留在钥匙串里；
//  2. 异步写 —— macOS 的 security 进程在钥匙串被锁或等待授权时会阻塞几十秒，
//     放在解锁主路径上会让「解锁」按钮看起来卡死（实测就是这样）。
func (a *App) storeKeyForBiometrics(dek []byte) {
	a.mu.RLock()
	enabled := a.config != nil && a.config.EnableBiometrics
	a.mu.RUnlock()
	if !enabled || len(dek) == 0 {
		return
	}
	hexKey := hex.EncodeToString(dek)
	go func() {
		defer func() { _ = recover() }()
		_ = keyring.Set(keyringService, keyringUser, hexKey)
	}()
}

// applyUnlocked 装填解锁后的内存状态（GUI 解锁与服务模式共用）。
func (a *App) applyUnlocked(vk *core.VaultKey, vault *core.Vault) {
	a.mu.Lock()
	a.session++ // 新会话：进行中的同步必须作废（见 triggerSync 的会话校验）
	if vk != nil {
		a.vaultKey = vk
		a.activeKey = vk.DEK
	} else {
		a.vaultKey = nil
		a.activeKey = nil
	}
	a.vault = vault
	a.mu.Unlock()
}

// LockInPlace 清空内存中的密钥与明文库，但保留进程与本地服务。
// 服务模式空闲锁定用：扩展随后会拿到 401，直到服务重启并重新解锁。
func (a *App) LockInPlace() {
	a.mu.Lock()
	hadData := a.activeKey != nil || a.vault != nil
	a.clearSecretsLocked()
	a.mu.Unlock()
	if hadData {
		// Argon2id 派生与库解析留下的 64MB 级临时内存尽快还给系统
		go debug.FreeOSMemory()
	}
}

// IsWindowActive 窗口是否处于可见、未最小化状态。
// 前端自动锁定用它判断「用户其实在后台常驻，不该按空闲锁定」。
func (a *App) IsWindowActive() bool {
	if a.ctx == nil {
		return true
	}
	if wailsRuntime.WindowIsMinimised(a.ctx) {
		return false
	}
	if wailsRuntime.WindowIsMaximised(a.ctx) || wailsRuntime.WindowIsFullscreen(a.ctx) {
		return true
	}
	return wailsRuntime.WindowIsNormal(a.ctx)
}

// ShowWindow 把窗口从最小化/隐藏状态恢复出来。
func (a *App) ShowWindow() {
	if a.ctx == nil {
		return
	}
	wailsRuntime.WindowUnminimise(a.ctx)
	wailsRuntime.WindowShow(a.ctx)
}

// HideToBackground 主动驻留后台（等价于点关闭按钮）。
func (a *App) HideToBackground() {
	if a.ctx == nil {
		return
	}
	wailsRuntime.WindowMinimise(a.ctx)
}

// QuitApp 请求真正退出（绕过「关窗驻留」逻辑并停止本地服务）。
func (a *App) QuitApp() {
	a.mu.Lock()
	a.quitting = true
	a.mu.Unlock()
	if a.server != nil {
		a.server.Stop()
	}
	if a.ctx == nil {
		return
	}
	go wailsRuntime.Quit(a.ctx)
}

// beforeClose 是 Wails 的 OnBeforeClose 回调：返回 true 阻止关闭。
// 后台常驻开启且库已解锁时改为最小化，让扩展继续可用；否则放行退出。
func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.RLock()
	quitting := a.quitting
	resident := a.config != nil && a.config.BackgroundResident()
	unlocked := a.activeKey != nil && a.vault != nil
	a.mu.RUnlock()

	if quitting || !resident || !unlocked {
		return false
	}
	// 最小化而非隐藏：macOS Dock / Windows 任务栏点击即可恢复，
	// 无需额外的托盘图标，窗口也不参与渲染（省掉大部分重绘开销）。
	wailsRuntime.WindowMinimise(ctx)
	return true
}

// GetKeepInBackground 是否关窗驻留后台。
func (a *App) GetKeepInBackground() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config != nil && a.config.BackgroundResident()
}

// SetKeepInBackground 更新驻留开关。
func (a *App) SetKeepInBackground(enable bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.SetBackgroundResident(enable)
	return core.SaveConfig(a.configPath, a.config)
}

// IsAutoStartSupported 当前平台是否支持开机自启。
func (a *App) IsAutoStartSupported() bool {
	return autostart.Supported()
}

// GetAutoStart 是否已开启开机自启。
func (a *App) GetAutoStart() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config != nil && a.config.AutoStart
}

// SetAutoStart 写入/移除开机自启项（以服务模式静默启动）。
func (a *App) SetAutoStart(enable bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位程序路径: %w", err)
	}
	// 本进程已占着端口时不要立刻拉起服务：新进程只会因端口占用退出。
	startNow := !a.server.Running()
	if err := autostart.Apply(enable, exe, []string{"--service"}, startNow); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.AutoStart = enable
	return core.SaveConfig(a.configPath, a.config)
}

// GetServiceStatus 汇总服务与驻留状态。
func (a *App) GetServiceStatus() ServiceStatus {
	st := a.server.Stats()
	a.mu.RLock()
	addr := a.configListenAddrLocked()
	resident := a.config != nil && a.config.BackgroundResident()
	auto := a.config != nil && a.config.AutoStart
	unlocked := a.activeKey != nil && a.vault != nil
	a.mu.RUnlock()

	exe, _ := os.Executable()
	out := ServiceStatus{
		Running:          st.Running,
		Addr:             addr,
		Requests:         st.Requests,
		LastRequestAt:    st.LastRequestAt,
		UptimeSeconds:    st.UptimeSeconds,
		Unlocked:         unlocked,
		KeepInBackground: resident,
		AutoStart:        auto,
		AutoStartSupport: autostart.Supported(),
		PID:              os.Getpid(),
		Executable:       exe,
	}
	if pid, saddr, ok := readServiceState(); ok {
		out.ServicePID = pid
		out.ServiceAddr = saddr
	}
	return out
}

// LockAndReload 立即锁定并让界面回到解锁页（菜单、快捷键等非前端入口使用）。
func (a *App) LockAndReload() {
	a.Lock()
	if a.ctx != nil {
		wailsRuntime.WindowReload(a.ctx)
	}
}

// DiagnoseSync 把「连接失败」拆成一步步的请求结果，返回人类可读的报告。
// 云端配置出问题时，用户往往只能看到一句「403/404」，无法判断是地址、凭据
// 还是目录权限的问题；按同步实际请求顺序探一遍，能直接指出卡在哪一环。
func (a *App) DiagnoseSync(provider string) (string, error) {
	if a.syncMgr == nil {
		return "", errors.New("同步模块未初始化")
	}
	p, ok := a.syncMgr.GetProviders()[provider]
	if !ok {
		return "", errors.New("尚未配置可用的云端同步（请先填写 WebDAV 信息并保存）")
	}
	wd, ok := p.(*core.ProviderWebDAV)
	if !ok {
		return "", fmt.Errorf("%s 暂不支持诊断", provider)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "同步方式：%s\n\n", provider)
	for _, st := range wd.Probe() {
		verdict := probeVerdict(st)
		fmt.Fprintf(&b, "• %s %s\n", st.Method, st.URL)
		if st.Status == 0 {
			fmt.Fprintf(&b, "  结果：%s\n\n", st.Detail)
			continue
		}
		fmt.Fprintf(&b, "  状态：HTTP %d —— %s\n", st.Status, verdict)
		if st.Detail != "" {
			fmt.Fprintf(&b, "  服务端：%s\n", st.Detail)
		}
		b.WriteString("\n")
	}
	b.WriteString("说明：PROPFIND 用于确认目录可访问，HEAD 用于确认密码库文件是否存在；\n" +
		"HEAD 返回 404 属于正常（首次同步前云端还没有文件）。")
	return b.String(), nil
}

// probeVerdict 把探测到的状态码翻译成结论。
func probeVerdict(st core.ProbeStep) string {
	switch {
	case st.Status == http.StatusUnauthorized:
		return "认证未通过：请确认用户名是完整邮箱，密码是「应用密码」而不是登录密码"
	case st.Status == http.StatusForbidden:
		return "请求被拒绝：路径无写权限，或请求过于频繁被限流（等 1~2 分钟后重试）"
	case st.Status == http.StatusNotFound:
		if st.Method == "HEAD" {
			return "云端还没有密码库文件（首次同步前正常）"
		}
		return "目录尚不存在（首次同步会自动创建）"
	case st.Status == http.StatusConflict:
		return "父目录尚不存在（首次同步会自动创建）"
	case st.Status == http.StatusMethodNotAllowed:
		return "服务端不支持该方法（HEAD 不支持时会自动回退到 PROPFIND）"
	case st.Status >= 200 && st.Status < 300, st.Status == http.StatusMultiStatus:
		return "正常"
	default:
		return "异常状态"
	}
}

// ---- 主密码 / 恢复码 / 跨库接入（信封加密 v2） ----

// VaultSecurityInfo 供设置页展示当前加密状态。
type VaultSecurityInfo struct {
	Locked      bool   `json:"locked"`      // 已锁定时下面几项没有意义
	Format      string `json:"format"`      // "v2"（信封加密）| "v1"（待升级）
	VaultID     string `json:"vaultId"`     // 库标识，多端据此判断是不是同一份
	HasRecovery bool   `json:"hasRecovery"` // 是否设置了恢复码
	SlotCount   int    `json:"slotCount"`   // 密钥槽数量
}

// GetVaultSecurityInfo 返回加密格式与恢复码状态。
func (a *App) GetVaultSecurityInfo() VaultSecurityInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	info := VaultSecurityInfo{Format: "v1"}
	if a.vaultKey == nil {
		info.Locked = true
		return info
	}
	if a.vaultKey.IsV2() {
		info.Format = "v2"
		info.VaultID = a.vaultKey.VaultID()
		info.HasRecovery = a.vaultKey.HasRecovery()
		// 只数真正可用的槽：已移除的恢复码留的是空槽墓碑，不该算进「几个密钥槽」
		for _, s := range a.vaultKey.Header.Slots {
			if s.Wrapped != "" {
				info.SlotCount++
			}
		}
	}
	return info
}

// VerifyMasterPassword 校验主密码（走密钥槽，不做密钥比对）。
func (a *App) VerifyMasterPassword(password string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.vaultKey != nil && a.vaultKey.VerifyPassword(password)
}

// ChangeMasterPassword 改主密码：只重新包裹 DEK，正文与历史都不重写。
func (a *App) ChangeMasterPassword(oldPassword, newPassword string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vaultKey == nil || a.vault == nil {
		return errors.New("密码库已锁定")
	}
	if !a.vaultKey.IsV2() {
		return errors.New("当前密码库尚未升级到信封加密格式，请先用主密码解锁一次")
	}
	if !a.vaultKey.VerifyPassword(oldPassword) {
		return errors.New("当前主密码不正确")
	}
	if len(strings.TrimSpace(newPassword)) < 8 {
		return errors.New("新主密码至少 8 位")
	}
	if err := a.vaultKey.ChangePassword(newPassword); err != nil {
		return err
	}
	if err := core.SaveVault(a.vaultPath, a.vaultKey, a.vault); err != nil {
		return fmt.Errorf("保存失败: %w", err)
	}
	// 新密钥槽必须尽快推上云端：否则改了密码却不再触发同步时，云端长期留着旧槽，
	// 另一台设备仍能用旧密码解锁，用户会以为「改密码没生效」。
	a.requestSync()
	// DEK 没变 → 钥匙串里的密钥继续有效，Touch ID 不受影响
	return nil
}

// GenerateRecoveryCode 生成恢复码（会替换旧的）。返回值只在此刻可见，务必备份。
func (a *App) GenerateRecoveryCode() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vaultKey == nil || a.vault == nil {
		return "", errors.New("密码库已锁定")
	}
	if !a.vaultKey.IsV2() {
		return "", errors.New("当前密码库尚未升级到信封加密格式，请先用主密码解锁一次")
	}
	code, err := a.vaultKey.AddRecovery()
	if err != nil {
		return "", err
	}
	if err := core.SaveVault(a.vaultPath, a.vaultKey, a.vault); err != nil {
		return "", fmt.Errorf("恢复码已生成但保存失败: %w", err)
	}
	// 同上：恢复码槽要尽快同步出去，否则新设备从云端拿不到可用恢复码。
	a.requestSync()
	return code, nil
}

// RemoveRecoveryCode 移除恢复码槽。
func (a *App) RemoveRecoveryCode() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vaultKey == nil || a.vault == nil {
		return errors.New("密码库已锁定")
	}
	if !a.vaultKey.IsV2() {
		return errors.New("当前密码库尚未升级到信封加密格式")
	}
	if err := a.vaultKey.RemoveRecovery(); err != nil {
		return err
	}
	if err := core.SaveVault(a.vaultPath, a.vaultKey, a.vault); err != nil {
		return err
	}
	// 墓碑槽也要推出去，否则别的设备会把已经删除的恢复码再推回来。
	a.requestSync()
	return nil
}

// CloudVaultInfo 云端库的可见信息（只读明文头，不解密）。
type CloudVaultInfo struct {
	Provider     string `json:"provider"`
	Exists       bool   `json:"exists"`
	Format       string `json:"format"`      // "v2" | "v1"
	VaultID      string `json:"vaultId"`     // 远端库标识，v1 为空
	SameVault    bool   `json:"sameVault"`   // 与本机是否同一份库
	HasRecovery  bool   `json:"hasRecovery"` // 远端是否可用恢复码接入
	Size         int64  `json:"size"`
	LastModified string `json:"lastModified"`
}

// CheckCloudVault 在同步前先看清云端那份库是什么：同库、异库、还是还没有。
func (a *App) CheckCloudVault(provider string) (CloudVaultInfo, error) {
	info := CloudVaultInfo{Provider: provider}
	if a.syncMgr == nil {
		return info, errors.New("同步模块未初始化")
	}
	p, ok := a.syncMgr.GetProviders()[provider]
	if !ok {
		return info, errors.New("尚未配置可用的云端同步")
	}
	blob, err := p.DownloadVault()
	if err != nil {
		if errors.Is(err, core.ErrRemoteFileNotFound) {
			return info, nil
		}
		return info, err
	}
	info.Exists = true
	info.Size = int64(len(blob))

	hdr, _, herr := core.PeekEnvelopeHeader(blob)
	if herr != nil {
		return info, herr
	}
	info.Format = "v1"
	if hdr != nil && hdr.HeaderVersion >= core.EnvelopeHeaderVersionV2 {
		info.Format = "v2"
		info.VaultID = hdr.VaultID
		info.HasRecovery = hdr.FindRecoverySlot() != nil
	}

	a.mu.RLock()
	localID := ""
	if a.vaultKey != nil {
		localID = a.vaultKey.VaultID()
	}
	dek := append([]byte(nil), a.activeKey...)
	a.mu.RUnlock()

	// 判断「是不是同一份库」以「能不能用本机 DEK 解开」为准 —— 比 vid 更可靠：
	// 本机若还是 v1（无 vid）或云端还没推上去，vid 比对会误判成「另一份库」。
	if len(dek) > 0 {
		if _, derr := core.LoadVaultFromData(blob, dek); derr == nil {
			info.SameVault = true
		}
	}
	if !info.SameVault && info.VaultID != "" && localID != "" && info.VaultID == localID {
		info.SameVault = true
	}

	if fi, ferr := p.GetFileInfo(); ferr == nil && fi != nil {
		info.LastModified = fi.LastModified
	}
	return info, nil
}

// JoinCloudVault 让本机接入云端那份已有的密码库。
//
// 典型场景：新设备先建了自己的库，配置同步时发现云端是另一份库（vid 不同），
// 此时用「云端库的主密码或恢复码」打开它，与本地字段级合并后**采用云端的 DEK 与
// 密钥槽**——从此两台设备就是同一份库了。
//
// mode: "merge"（默认，保留两边数据）| "replace"（丢弃本地，完全用云端）。
func (a *App) JoinCloudVault(provider, secret, mode string) error {
	// 接入会整份换掉密钥材料并推送合并结果，必须与正在跑的同步互斥：
	// 否则那轮同步会用旧库的密文把我们刚推上去的结果覆盖掉，云端最后停在旧库上。
	a.syncMu.Lock()
	defer a.syncMu.Unlock()

	if a.syncMgr == nil {
		return errors.New("同步模块未初始化")
	}
	p, ok := a.syncMgr.GetProviders()[provider]
	if !ok {
		return errors.New("尚未配置可用的云端同步")
	}
	blob, err := p.DownloadVault()
	if err != nil {
		if errors.Is(err, core.ErrRemoteFileNotFound) {
			return errors.New("云端还没有密码库文件，直接同步即可")
		}
		return err
	}

	remoteKey, matched, err := core.OpenVaultKeyWithSecret(blob, secret)
	if err != nil {
		return err
	}
	if !remoteKey.IsV2() {
		// 云端是 v1 存量库：用同一个凭据升级，之后双方都是 v2
		if uerr := remoteKey.Upgrade(secret); uerr != nil {
			return uerr
		}
	}
	remoteVault, err := core.VaultFromKey(remoteKey, blob)
	if err != nil {
		if matched == core.SlotRecovery {
			return errors.New("恢复码能解开密钥，但正文解密失败，云端文件可能已损坏")
		}
		return errors.New("主密码能解开密钥，但正文解密失败，云端文件可能已损坏")
	}

	a.mu.Lock()
	if a.vault == nil || a.activeKey == nil {
		a.mu.Unlock()
		return errors.New("密码库已锁定，请先解锁后再接入")
	}
	merged := remoteVault
	if mode != "replace" {
		dev := a.deviceIDLocked()
		merged = core.MergeVaults(a.vault, remoteVault, dev, time.Now().UnixMilli())
	}
	// 备份本地库，再换成云端的密钥材料
	if raw, rerr := os.ReadFile(a.vaultPath); rerr == nil {
		_ = os.WriteFile(fmt.Sprintf("%s.bak.join-%d", a.vaultPath, time.Now().Unix()), raw, 0600)
	}
	// 用主密码接入时顺手把旧参数的槽升级掉（恢复码接入拿不到主密码，只能留到下次）
	if matched == core.SlotPassword && !remoteKey.KDFUpToDate() {
		if err := remoteKey.RefreshPasswordSlot(secret); err == nil {
			fmt.Println("[Vault] 接入云端库时已升级密钥槽参数")
		}
	}
	a.activeKey = remoteKey.DEK
	a.vaultKey = remoteKey
	a.vault = merged
	a.session++ // 换了整套密钥材料 → 换会话，避免任何在途同步的结果再合并进来
	saveErr := core.SaveVault(a.vaultPath, a.vaultKey, a.vault)
	a.mu.Unlock()
	if saveErr != nil {
		return fmt.Errorf("接入后落盘失败: %w", saveErr)
	}

	a.storeKeyForBiometrics(remoteKey.DEK)
	a.notifyVaultChanged("join")

	// 推回云端与其它 provider，保证多端一致
	if raw, rerr := os.ReadFile(a.vaultPath); rerr == nil {
		var problems []string
		for name, prov := range a.syncMgr.GetProviders() {
			if uerr := prov.UploadVault(raw); uerr != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, uerr))
			}
		}
		if len(problems) > 0 {
			return fmt.Errorf("本地已接入并保存，但推送失败：%s", strings.Join(problems, "；"))
		}
	}
	return nil
}
