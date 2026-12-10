package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localpass/core"
)

// newEnvelopeApp 在独立 HOME 下造一个 App（不启动窗口，本地服务绑随机端口，避免测试互相抢 4848）。
func newEnvelopeApp(t *testing.T) *App {
	t.Helper()
	app := NewApp()
	app.config.ServiceAddr = "127.0.0.1:0"
	app.server.Stop()
	// 测试结束前把后台同步排干净，否则它会在 TempDir 清理时往目录里写文件
	t.Cleanup(func() { app.waitSyncIdle(30 * time.Second) })
	return app
}

func readHeader(t *testing.T, path string) *core.EnvelopeHeader {
	t.Helper()
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读文件失败: %v", err)
	}
	h, _, err := core.PeekEnvelopeHeader(blob)
	if err != nil {
		t.Fatalf("解析文件头失败: %v", err)
	}
	return h
}

// 新建的库必须是信封加密格式（hv=2 + vid + 密码槽）。
func TestInitVaultCreatesEnvelopeV2(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := newEnvelopeApp(t)

	if err := app.InitVault("master-pass"); err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	h := readHeader(t, app.vaultPath)
	if h == nil || h.HeaderVersion != core.EnvelopeHeaderVersionV2 {
		t.Fatalf("应为 hv=2，实际 %+v", h)
	}
	if h.VaultID == "" {
		t.Fatal("缺少 vid")
	}
	info := app.GetVaultSecurityInfo()
	if info.Format != "v2" || info.HasRecovery || info.SlotCount != 1 {
		t.Fatalf("安全信息不对: %+v", info)
	}
}

// 存量 v1 库首次用密码解锁时应自动升级到 v2，且数据不丢、原文件有备份。
func TestUnlockUpgradesV1Vault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 手工造一份 v1 文件（老版本写出来的样子）
	dir := filepath.Join(home, ".localpass")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "vault.dat")
	salt, _ := core.GenerateSalt()
	key := core.DeriveKey("legacy-pass", salt)
	v := core.NewEmptyVault()
	v.ApplyCreate(core.PasswordItem{Title: "GitHub", Username: "alice", Password: "p1", URL: "https://github.com"}, core.SourceUI, "dev", 1000)
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := core.EncodeEnvelope(key, salt, core.CurrentSchema, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}

	app := newEnvelopeApp(t)
	if err := app.UnlockVault("legacy-pass"); err != nil {
		t.Fatalf("解锁失败: %v", err)
	}
	h := readHeader(t, path)
	if h == nil || h.HeaderVersion != core.EnvelopeHeaderVersionV2 {
		t.Fatalf("应已升级为 v2，实际 %+v", h)
	}
	if got := app.GetVaultSecurityInfo(); got.Format != "v2" || got.VaultID != h.VaultID {
		t.Fatalf("内存状态未同步升级: %+v", got)
	}
	app.mu.RLock()
	items := len(app.vault.VisibleItems())
	app.mu.RUnlock()
	if items != 1 {
		t.Fatalf("升级后条目数不对: %d", items)
	}
	// 备份文件存在
	matches, _ := filepath.Glob(path + ".bak.v1-*")
	if len(matches) == 0 {
		t.Fatal("升级前应留下备份")
	}
	// 升级后仍能用原密码解锁
	blob2, _ := os.ReadFile(path)
	if _, err := core.OpenVaultKey(blob2, "legacy-pass"); err != nil {
		t.Fatalf("升级后原密码应可解锁: %v", err)
	}
}

// 改主密码：旧密码失效、新密码可用、数据与 DEK 保持不变。
func TestChangeMasterPassword(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := newEnvelopeApp(t)
	if err := app.InitVault("old-pass-1"); err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	if err := app.AddPassword(core.PasswordItem{Title: "A", Username: "u", Password: "p"}); err != nil {
		t.Fatalf("添加条目失败: %v", err)
	}
	app.mu.RLock()
	dekBefore := append([]byte(nil), app.activeKey...)
	app.mu.RUnlock()

	if err := app.ChangeMasterPassword("wrong-old", "new-pass-1"); err == nil {
		t.Fatal("旧密码错误时应拒绝")
	}
	if err := app.ChangeMasterPassword("old-pass-1", "new-pass-1"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	app.mu.RLock()
	dekAfter := append([]byte(nil), app.activeKey...)
	items := len(app.vault.VisibleItems())
	app.mu.RUnlock()
	if string(dekBefore) != string(dekAfter) {
		t.Fatal("改密不应更换 DEK")
	}
	if items != 1 {
		t.Fatalf("条目数变了: %d", items)
	}

	if !app.VerifyMasterPassword("new-pass-1") {
		t.Fatal("新密码应校验通过")
	}
	if app.VerifyMasterPassword("old-pass-1") {
		t.Fatal("旧密码应校验失败")
	}

	// 重新打开：旧密码打不开，新密码可以
	app2 := newEnvelopeApp(t)
	if err := app2.UnlockVault("old-pass-1"); err == nil {
		t.Fatal("旧密码不应再能解锁")
	}
	if err := app2.UnlockVault("new-pass-1"); err != nil {
		t.Fatalf("新密码应能解锁: %v", err)
	}
}

// 恢复码：生成后能独立解锁，移除后失效。
func TestRecoveryCodeUnlock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := newEnvelopeApp(t)
	if err := app.InitVault("master-pass"); err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	if err := app.AddPassword(core.PasswordItem{Title: "Mail", Username: "me", Password: "pw"}); err != nil {
		t.Fatal(err)
	}

	code, err := app.GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	if len(core.NormalizeRecoveryCode(code)) != 32 {
		t.Fatalf("恢复码格式不对: %s", code)
	}
	if !app.GetVaultSecurityInfo().HasRecovery {
		t.Fatal("应标记为已设置恢复码")
	}
	// 恢复码不能明文落盘
	if raw, _ := os.ReadFile(app.vaultPath); strings.Contains(string(raw), core.NormalizeRecoveryCode(code)) {
		t.Fatal("恢复码不应出现在密码库文件中")
	}

	app2 := newEnvelopeApp(t)
	if err := app2.UnlockWithRecoveryCode("AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"); err == nil {
		t.Fatal("错误恢复码不应解锁")
	}
	if err := app2.UnlockWithRecoveryCode(code); err != nil {
		t.Fatalf("恢复码解锁失败: %v", err)
	}
	app2.mu.RLock()
	n := len(app2.vault.VisibleItems())
	app2.mu.RUnlock()
	if n != 1 {
		t.Fatalf("恢复码解锁后条目数不对: %d", n)
	}

	// 移除恢复码后失效
	if err := app.RemoveRecoveryCode(); err != nil {
		t.Fatalf("移除恢复码失败: %v", err)
	}
	app3 := newEnvelopeApp(t)
	if err := app3.UnlockWithRecoveryCode(code); err == nil {
		t.Fatal("移除后恢复码不应再可用")
	}
	if err := app3.UnlockVault("master-pass"); err != nil {
		t.Fatalf("主密码仍应可用: %v", err)
	}
}

// 新设备自建库后接入云端已有库：两边数据合并，之后 vid 一致、能继续同步。
func TestJoinCloudVaultMergesBothSides(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	// 设备 A：主库
	t.Setenv("HOME", t.TempDir())
	appA := newEnvelopeApp(t)
	if err := appA.InitVault("pass-A"); err != nil {
		t.Fatalf("A 初始化失败: %v", err)
	}
	if err := appA.AddPassword(core.PasswordItem{Title: "FromA", Username: "a", Password: "pa", URL: "https://a.example"}); err != nil {
		t.Fatal(err)
	}
	if err := appA.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("A 配置同步失败: %v", err)
	}

	// 设备 B：自己新建的库，里面已有存量数据
	t.Setenv("HOME", t.TempDir())
	appB := newEnvelopeApp(t)
	if err := appB.InitVault("pass-B"); err != nil {
		t.Fatalf("B 初始化失败: %v", err)
	}
	if err := appB.AddPassword(core.PasswordItem{Title: "FromB", Username: "b", Password: "pb", URL: "https://b.example"}); err != nil {
		t.Fatal(err)
	}
	if err := appB.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("B 配置同步失败: %v", err)
	}

	// 同步前先看清：这是另一份库
	info, err := appB.CheckCloudVault("webdav")
	if err != nil {
		t.Fatalf("检查云端库失败: %v", err)
	}
	if !info.Exists || info.SameVault {
		t.Fatalf("应识别为「存在但不是同一份库」: %+v", info)
	}
	if info.Format != "v2" || info.VaultID == "" {
		t.Fatalf("云端应是 v2 且带 vid: %+v", info)
	}
	// 直接同步必须失败（不能悄悄覆盖）
	if err := appB.TriggerManualSync(); err == nil {
		t.Fatal("异库直接同步应失败并给出提示")
	}

	// 用 A 的主密码接入
	if err := appB.JoinCloudVault("webdav", "pass-A", "merge"); err != nil {
		t.Fatalf("接入失败: %v", err)
	}
	appB.mu.RLock()
	titles := map[string]bool{}
	for _, it := range appB.vault.VisibleItems() {
		titles[it.Title] = true
	}
	appB.mu.RUnlock()
	if !titles["FromA"] || !titles["FromB"] {
		t.Fatalf("合并应保留两边数据，实际: %v", titles)
	}
	if got := appB.GetVaultSecurityInfo(); got.VaultID != info.VaultID {
		t.Fatalf("接入后应采用云端的 vid: %+v", got)
	}

	// A 侧再次同步应能解开（DEK 已统一）
	if err := appA.TriggerManualSync(); err != nil {
		t.Fatalf("A 侧同步失败: %v", err)
	}
	appA.mu.RLock()
	aTitles := map[string]bool{}
	for _, it := range appA.vault.VisibleItems() {
		aTitles[it.Title] = true
	}
	appA.mu.RUnlock()
	if !aTitles["FromB"] {
		t.Fatalf("B 的数据应回流到 A，实际: %v", aTitles)
	}
}

// 接入时凭据错误：本地库不能被破坏。
func TestJoinCloudVaultWrongSecretKeepsLocal(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	t.Setenv("HOME", t.TempDir())
	appA := newEnvelopeApp(t)
	if err := appA.InitVault("pass-A"); err != nil {
		t.Fatal(err)
	}
	if err := appA.AddPassword(core.PasswordItem{Title: "OnlyA", Password: "pa"}); err != nil {
		t.Fatal(err)
	}
	if err := appA.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", t.TempDir())
	appB := newEnvelopeApp(t)
	if err := appB.InitVault("pass-B"); err != nil {
		t.Fatal(err)
	}
	if err := appB.AddPassword(core.PasswordItem{Title: "OnlyB", Password: "pb"}); err != nil {
		t.Fatal(err)
	}
	if err := appB.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatal(err)
	}

	appB.mu.RLock()
	before := appB.GetVaultSecurityInfo()
	appB.mu.RUnlock()

	if err := appB.JoinCloudVault("webdav", "wrong-secret", "merge"); err == nil {
		t.Fatal("凭据错误应失败")
	}
	if got := appB.GetVaultSecurityInfo(); got.VaultID != before.VaultID {
		t.Fatal("失败时不应改动本地库的 vid")
	}
	appB.mu.RLock()
	items := len(appB.vault.VisibleItems())
	appB.mu.RUnlock()
	if items != 1 {
		t.Fatalf("本地数据应收损，实际 %d 条", items)
	}
	// 本地库仍能用原主密码解锁（数据没被弄坏）
	if err := appB.UnlockVault("pass-B"); err != nil {
		t.Fatalf("失败后本地库应仍可解锁: %v", err)
	}
}

// 锁定后内存里不能残留 DEK（只置 nil 不够，堆上的字节还在）。
func TestLockClearsKeyMaterial(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := newEnvelopeApp(t)
	if err := app.InitVault("master-pass"); err != nil {
		t.Fatalf("初始化失败: %v", err)
	}
	app.mu.RLock()
	vk := app.vaultKey // 与 activeKey 共用同一块底层数组，清零效果可在它上面观察
	app.mu.RUnlock()
	if vk == nil || len(vk.DEK) != 32 {
		t.Fatal("解锁后应有密钥材料")
	}

	app.Lock()

	app.mu.RLock()
	cleared := app.activeKey == nil && app.vaultKey == nil && app.vault == nil
	app.mu.RUnlock()
	if !cleared {
		t.Fatal("锁定后应清空 activeKey / vaultKey / vault")
	}
	for _, b := range vk.DEK {
		if b != 0 {
			t.Fatal("DEK 字节应被清零")
		}
	}
}

// 改主密码后，另一台用旧密码解锁的设备同步回来，不能把云端的密码槽覆盖回旧的。
func TestPasswordChangePropagatesAcrossDevices(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	// 设备 A：新建 v2 库并上传
	t.Setenv("HOME", t.TempDir())
	appA := newEnvelopeApp(t)
	if err := appA.InitVault("pass-one"); err != nil {
		t.Fatalf("A 初始化失败: %v", err)
	}
	if err := appA.AddPassword(core.PasswordItem{Title: "Site", Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := appA.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("A 配置同步失败: %v", err)
	}
	blobA, err := os.ReadFile(appA.vaultPath)
	if err != nil {
		t.Fatal(err)
	}

	// 设备 B：拿到同一份库文件（模拟已复制 vault.dat 的旧设备）
	t.Setenv("HOME", t.TempDir())
	appB := newEnvelopeApp(t)
	if err := os.MkdirAll(filepath.Dir(appB.vaultPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appB.vaultPath, blobA, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appB.UnlockVault("pass-one"); err != nil {
		t.Fatalf("B 解锁失败: %v", err)
	}
	if err := appB.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("B 配置同步失败: %v", err)
	}

	// A 改密码并推送
	if err := appA.ChangeMasterPassword("pass-one", "pass-two"); err != nil {
		t.Fatalf("A 改密失败: %v", err)
	}
	if err := appA.TriggerManualSync(); err != nil {
		t.Fatalf("A 同步失败: %v", err)
	}

	// B 仍用旧密码解锁，同步后不应把云端的密码槽改回旧密码
	if err := appB.TriggerManualSync(); err != nil {
		t.Fatalf("B 同步失败: %v", err)
	}
	cloud := stub.content()
	if len(cloud) == 0 {
		t.Fatal("云端没有内容")
	}
	if _, err := core.OpenVaultKey(cloud, "pass-two"); err != nil {
		t.Fatalf("云端应能用新密码打开: %v", err)
	}
	if _, err := core.OpenVaultKey(cloud, "pass-one"); err == nil {
		t.Fatal("云端不应还能用旧密码打开（说明旧密钥槽把新槽覆盖了）")
	}
}

// 云端放着「另一份库」时，同步必须失败且**不得采纳**它的密钥槽：
// 那套槽包裹的是别人的 DEK，并进来就会让本机主密码解出错误密钥。
func TestSyncDoesNotAdoptForeignSlots(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	// B 先把自己的库推上去
	t.Setenv("HOME", t.TempDir())
	appB := newEnvelopeApp(t)
	if err := appB.InitVault("pass-bbb"); err != nil {
		t.Fatal(err)
	}
	if err := appB.AddPassword(core.PasswordItem{Title: "B-only", Password: "pb"}); err != nil {
		t.Fatal(err)
	}
	if err := appB.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatal(err)
	}

	// A 用同一个云端，但自己是另一份库
	t.Setenv("HOME", t.TempDir())
	appA := newEnvelopeApp(t)
	if err := appA.InitVault("pass-aaa"); err != nil {
		t.Fatal(err)
	}
	if err := appA.AddPassword(core.PasswordItem{Title: "A-only", Password: "pa"}); err != nil {
		t.Fatal(err)
	}
	if err := appA.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatal(err)
	}

	if err := appA.TriggerManualSync(); err == nil {
		t.Fatal("异库同步应失败")
	}
	if !appA.VerifyMasterPassword("pass-aaa") {
		t.Fatal("同步失败后本机主密码必须仍然有效（说明没被别人的槽污染）")
	}
	appA.mu.RLock()
	items := len(appA.vault.VisibleItems())
	appA.mu.RUnlock()
	if items != 1 {
		t.Fatalf("本机数据不应被改动，实际 %d 条", items)
	}
	// 本机仍能正常重新解锁
	appA.Lock()
	if err := appA.UnlockVault("pass-aaa"); err != nil {
		t.Fatalf("重新解锁失败: %v", err)
	}
}
