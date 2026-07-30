package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"localpass/core"
	localSync "localpass/sync"

	"github.com/google/uuid"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/zalando/go-keyring"
)

const keyringService = "LocalPassApp"
const keyringUser = "vaultKey"

// App struct
type App struct {
	ctx        context.Context
	vaultPath  string
	configPath string
	activeKey  []byte
	vault      *core.Vault
	server     *core.LocalServer
	config     *core.Config
	syncMgr    *core.SyncManager
	auditMgr   *core.AuditManager
}

// NewApp creates a new App application struct
func NewApp() *App {
	home, _ := os.UserHomeDir()
	appDir := filepath.Join(home, ".localpass")
	os.MkdirAll(appDir, 0700)
	
	app := &App{
		vaultPath:  filepath.Join(appDir, "vault.dat"),
		configPath: filepath.Join(appDir, "config.json"),
	}
	app.config, _ = core.LoadConfig(app.configPath)
	app.syncMgr = core.NewSyncManager(app.config, app.configPath, app.vaultPath)
	app.auditMgr = core.NewAuditManager(app.config, filepath.Join(appDir, "audit.json"))
	app.server = core.NewLocalServer(app.GetPasswords, app.AddPassword, app.auditMgr)
	return app
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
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

	// We use a fixed salt for simplicity in this demo, but in production,
	// you'd generate a random salt and prepend it to the ciphertext.
	salt := []byte("localpass-static-salt-v1") 
	key := core.DeriveKey(password, salt)

	emptyVault := &core.Vault{
		Items: []core.PasswordItem{},
	}

	err := core.SaveVault(a.vaultPath, key, emptyVault)
	if err != nil {
		return err
	}
	
	if raw, err := os.ReadFile(a.vaultPath); err == nil {
		a.syncMgr.SyncUp(raw)
	}

	a.activeKey = key
	a.vault = emptyVault
	
	// Save to keyring for biometric unlock
	keyHex := hex.EncodeToString(key)
	_ = keyring.Set(keyringService, keyringUser, keyHex)
	
	// Start local server for browser extension
	a.server.Start()
	return nil
}

// UnlockVault attempts to decrypt the vault using the given master password.
func (a *App) UnlockVault(password string) error {
	salt := []byte("localpass-static-salt-v1")
	key := core.DeriveKey(password, salt)

	vault, err := core.LoadVault(a.vaultPath, key)
	if err != nil {
		return errors.New("invalid password or corrupted vault")
	}

	a.activeKey = key
	a.vault = vault
	
	// Save to keyring for biometric unlock
	keyHex := hex.EncodeToString(key)
	_ = keyring.Set(keyringService, keyringUser, keyHex)
	
	// Start local server for browser extension
	a.server.Start()
	
	// Trigger background sync down & merge
	go a.TriggerManualSync()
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

	vault, err := core.LoadVault(a.vaultPath, key)
	if err != nil {
		return errors.New("failed to decrypt vault with biometric key")
	}

	a.activeKey = key
	a.vault = vault
	a.server.Start()
	
	// Trigger background sync down & merge
	go a.TriggerManualSync()

	return nil
}

// IsUnlocked returns true if the vault is currently unlocked in memory.
func (a *App) IsUnlocked() bool {
	return a.activeKey != nil && a.vault != nil
}

// Lock clears the memory and stops the server
func (a *App) Lock() {
	a.server.Stop()
	a.activeKey = nil
	a.vault = nil
}

// GetPasswords returns the list of passwords if unlocked.
func (a *App) GetPasswords() ([]core.PasswordItem, error) {
	if !a.IsUnlocked() {
		return nil, errors.New("vault is locked")
	}
	return a.vault.Items, nil
}

func getHost(rawUrl string) string {
	if rawUrl == "" {
		return ""
	}
	if !strings.HasPrefix(rawUrl, "http://") && !strings.HasPrefix(rawUrl, "https://") {
		rawUrl = "https://" + rawUrl
	}
	u, err := url.Parse(rawUrl)
	if err != nil {
		return rawUrl
	}
	return u.Host
}

// AddPassword adds a new password item or merges it if it already exists.
func (a *App) AddPassword(item core.PasswordItem) error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}

	item.UpdatedAt = time.Now().UnixMilli()
	if item.ID == "" {
		item.ID = uuid.New().String()
	}
	
	// Check for duplicates to merge
	merged := false
	newHost := getHost(item.URL)
	
	if item.Type == "password" || item.Type == "passkey" {
		for i := range a.vault.Items {
			existing := &a.vault.Items[i]
			
			// Only merge same type
			if existing.Type != item.Type {
				continue
			}
			
			// Match criteria: Username and Host
			if strings.EqualFold(existing.Username, item.Username) && existing.Username != "" {
				existHost := getHost(existing.URL)
				if existHost == newHost && newHost != "" {
					// Merge data
					if item.Type == "password" {
						existing.Password = item.Password
					} else if item.Type == "passkey" && item.Passkey != nil {
						existing.Passkey = item.Passkey
					}
					// Update TOTP if provided
					if item.TOTPSecret != "" {
						existing.TOTPSecret = item.TOTPSecret
					}
					// Update metadata
					existing.UpdatedAt = item.UpdatedAt
					if item.URL != "" && existing.URL == "" {
						existing.URL = item.URL
					}
					merged = true
					break
				}
			}
		}
	}
	
	if !merged {
		a.vault.Items = append(a.vault.Items, item)
	}
	
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Add Password", item.URL, "SUCCESS", "")
	}
	return a.saveAndSync()
}

func (a *App) saveAndSync() error {
	err := core.SaveVault(a.vaultPath, a.activeKey, a.vault)
	if err != nil {
		return err
	}
	
	// Upload to cloud if auto mode is enabled
	provider, settings := a.GetSyncConfig()
	if provider != "" && provider != "none" {
		if mode, ok := settings["syncMode"]; !ok || mode != "manual" {
			go a.TriggerManualSync()
		} else {
			fmt.Println("[Sync] SyncMode=manual, 跳过自动上传。")
		}
	}
	return nil
}

// TriggerManualSync handles the pull-merge-push flow.
func (a *App) TriggerManualSync() error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}

	provider, _ := a.GetSyncConfig()
	if provider == "" || provider == "none" {
		return errors.New("no sync provider configured")
	}

	if a.syncMgr == nil || a.syncMgr.Provider() == nil {
		return errors.New("sync manager not initialized")
	}

	fmt.Println("[Sync] Starting pull-and-merge sync...")

	// 1. Download
	remoteRaw, err := a.syncMgr.Provider().DownloadVault()
	if err != nil {
		if err.Error() == "file not found" {
			// First time sync, just push local
			raw, err := os.ReadFile(a.vaultPath)
			if err == nil {
				a.syncMgr.SyncUp(raw)
			}
			return err
		}
		return fmt.Errorf("download failed: %w", err)
	}

	// 2. Decrypt remote vault
	remoteVault, err := core.LoadVaultFromData(remoteRaw, a.activeKey)
	if err != nil {
		return fmt.Errorf("failed to decrypt remote vault: %w", err)
	}

	// 3. Merge
	a.vault = core.MergeVaults(a.vault, remoteVault)

	// 4. Save local
	err = core.SaveVault(a.vaultPath, a.activeKey, a.vault)
	if err != nil {
		return fmt.Errorf("failed to save merged vault: %w", err)
	}

	// 5. Upload merged state
	raw, err := os.ReadFile(a.vaultPath)
	if err == nil {
		a.syncMgr.SyncUp(raw)
	}
	fmt.Println("[Sync] Sync finished successfully.")
	return nil
}
func (a *App) DeletePassword(id string) error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}
	
	newItems := make([]core.PasswordItem, 0, len(a.vault.Items))
	for _, item := range a.vault.Items {
		if item.ID == id {
			a.vault.DeletedIDs = append(a.vault.DeletedIDs, id)
		} else {
			newItems = append(newItems, item)
		}
	}
	a.vault.Items = newItems
	
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Delete Password", id, "SUCCESS", "")
	}
	return a.saveAndSync()
}

// HardDeletePassword permanently deletes a password item.
func (a *App) HardDeletePassword(id string) error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}
	
	newItems := []core.PasswordItem{}
	for _, item := range a.vault.Items {
		if item.ID != id {
			newItems = append(newItems, item)
		}
	}
	a.vault.Items = newItems
	
	if a.auditMgr != nil {
		a.auditMgr.LogEvent("VAULT", "Hard Delete Password", id, "SUCCESS", "")
	}
	return a.saveAndSync()
}

// RestorePassword is no longer used since we hard delete everything to save space.
func (a *App) RestorePassword(id string) error {
	return errors.New("restore not supported, item was permanently deleted")
}

// ClearClipboard clears the system clipboard for security
func (a *App) ClearClipboard() {
	wailsRuntime.ClipboardSetText(a.ctx, "")
}

// UpdatePassword updates an existing password item.
func (a *App) UpdatePassword(item core.PasswordItem) error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}
	fmt.Printf("DEBUG UpdatePassword received item: %+v\n", item)

	found := false
	for i, existing := range a.vault.Items {
		if existing.ID == item.ID {
			// Record history if password changed
			if existing.Password != "" && existing.Password != item.Password {
				newHist := core.PasswordHistory{
					Password:  existing.Password,
					Timestamp: time.Now().Unix(),
				}
				item.History = append(existing.History, newHist)
			} else {
				item.History = existing.History
			}
			
			item.UpdatedAt = time.Now().UnixMilli()
			a.vault.Items[i] = item

			if a.auditMgr != nil {
				a.auditMgr.LogEvent("VAULT", "Update Password", item.URL, "SUCCESS", "")
			}
			found = true
			break
		}
	}

	if !found {
		return errors.New("password not found")
	}

	return a.saveAndSync()
}

// ConfigWebDAV tests the connection to a WebDAV server and performs an initial push.
func (a *App) ConfigWebDAV(url, username, password string) error {
	if !a.IsUnlocked() {
		return errors.New("vault is locked")
	}

	provider := localSync.NewWebDAVProvider(url, username, password)
	if err := provider.Init(); err != nil {
		return errors.New("failed to connect to WebDAV: " + err.Error())
	}

	// Read current encrypted vault from disk
	blob, err := os.ReadFile(a.vaultPath)
	if err != nil {
		return err
	}

	// Push to cloud
	if err := provider.Push(blob); err != nil {
		return errors.New("failed to push to WebDAV: " + err.Error())
	}

	return nil
}

// ImportCSV parses a browser-exported CSV string, imports all valid passwords
// into the vault, and returns a result summary (total / imported / skipped).
func (a *App) ImportCSV(csvContent string) (*core.CSVImportResult, error) {
	if !a.IsUnlocked() {
		return nil, errors.New("vault is locked")
	}

	items, result, err := core.ParseCSVPasswords(csvContent)
	if err != nil {
		return nil, err
	}

	a.vault.Items = append(a.vault.Items, items...)
	if saveErr := a.saveAndSync(); saveErr != nil {
		return nil, saveErr
	}

	return result, nil
}

// VaultInfo holds metadata about the local vault file.
type VaultInfo struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes"`
	SizeHuman string `json:"sizeHuman"`
	Exists    bool   `json:"exists"`
}

// GetVaultInfo returns the path and file size of the encrypted vault on disk.
func (a *App) GetVaultInfo() VaultInfo {
	info := VaultInfo{Path: a.vaultPath}
	fi, err := os.Stat(a.vaultPath)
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
	dir := filepath.Dir(a.vaultPath)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		// -R selects (highlights) the specific file
		cmd = exec.Command("open", "-R", a.vaultPath)
	case "windows":
		cmd = exec.Command("explorer", "/select,", a.vaultPath)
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
	return a.config.AutoLockMinutes
}

// SetAutoLockMinutes updates the preference and saves it to disk.
func (a *App) SetAutoLockMinutes(minutes int) error {
	a.config.AutoLockMinutes = minutes
	return core.SaveConfig(a.configPath, a.config)
}

// GetEnableBiometrics returns the user's preference for biometric unlock.
func (a *App) GetEnableBiometrics() bool {
	return a.config.EnableBiometrics
}

// SetEnableBiometrics updates the preference and saves it to disk.
func (a *App) SetEnableBiometrics(enable bool) error {
	a.config.EnableBiometrics = enable
	return core.SaveConfig(a.configPath, a.config)
}

// ExportCSV returns all passwords in standard CSV format as a string.
// The frontend can trigger a file download with this content.
func (a *App) ExportCSV() (string, error) {
	if !a.IsUnlocked() {
		return "", errors.New("vault is locked")
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)

	// Write header
	header := []string{"title", "url", "username", "password", "notes", "isFavorite"}
	if err := writer.Write(header); err != nil {
		return "", err
	}

	// Write data
	for _, item := range a.vault.Items {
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

// UpdateSyncConfig updates the cloud sync configuration
func (a *App) UpdateSyncConfig(provider string, settings map[string]string) error {
	return a.syncMgr.UpdateConfig(provider, settings)
}

// GetSyncConfig returns the current cloud sync configuration
func (a *App) GetSyncConfig() (string, map[string]string) {
	if a.config == nil {
		return "", nil
	}
	return a.config.SyncProvider, a.config.SyncSettings
}

// PerformOneDriveAuth starts the seamless localhost OAuth flow for OneDrive
func (a *App) PerformOneDriveAuth() (string, error) {
	return core.PerformOneDriveLoopbackAuth()
}

// PerformGDriveAuth starts the seamless localhost OAuth flow for Google Drive
func (a *App) PerformGDriveAuth() (string, error) {
	return core.PerformGDriveLoopbackAuth()
}

// GetRemoteFileInfo fetches the cloud file information
func (a *App) GetRemoteFileInfo() (*core.RemoteFileInfo, error) {
	p := a.syncMgr.Provider()
	if p == nil {
		return nil, errors.New("尚未配置云端同步")
	}
	return p.GetFileInfo()
}

// GetRemoteUserInfo fetches the currently logged in user info for the cloud provider
func (a *App) GetRemoteUserInfo() (string, error) {
	p := a.syncMgr.Provider()
	if p == nil {
		return "", errors.New("尚未配置云端同步")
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

// ExportExtension copies the embedded extension files to the Downloads folder and opens it
func (a *App) ExportExtension() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	
	destDir := filepath.Join(home, "Downloads", "LocalPass-Extension")
	
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return "", err
	}
	
	entries, err := extensionFS.ReadDir("browser-extension")
	if err != nil {
		return "", err
	}
	
	for _, entry := range entries {
		data, err := extensionFS.ReadFile(filepath.Join("browser-extension", entry.Name()))
		if err != nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(destDir, entry.Name()), data, 0644); err != nil {
			return "", err
		}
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
	return a.config.EnableAuditLog
}

// SetEnableAuditLog updates the setting
func (a *App) SetEnableAuditLog(enable bool) error {
	a.config.EnableAuditLog = enable
	return core.SaveConfig(a.configPath, a.config)
}
