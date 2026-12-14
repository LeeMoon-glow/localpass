// 信封加密（hv=2）、KDF 参数升级与墓碑语义的流程测试。

package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"localpass/core"
)

// ---- 来自 envelope_flow_test.go ----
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

// ---- 来自 kdf_upgrade_test.go ----
// 造一份「2.0.4 参数（t=1、64 MiB）」的 v2 密码库，用来验证解锁时的就地升级。
func writeLegacyKDFVault(t *testing.T, path, password string) {
	t.Helper()

	dek := make([]byte, 32)
	salt := make([]byte, 16)
	if _, err := rand.Read(dek); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	wrapped, err := core.Encrypt(core.DeriveKeyWith(password, salt, core.LegacyKDFParams), dek)
	if err != nil {
		t.Fatalf("包裹 DEK 失败: %v", err)
	}
	hdr := &core.EnvelopeHeader{
		HeaderVersion: core.EnvelopeHeaderVersionV2,
		Schema:        core.CurrentSchema,
		Enc:           core.EncName,
		VaultID:       "11111111-2222-3333-4444-555555555555",
		Created:       time.Now().UnixMilli(),
		Slots: []core.KeySlot{{
			Type:    core.SlotPassword,
			KDF:     core.LegacyKDFName,
			Salt:    base64.StdEncoding.EncodeToString(salt),
			Wrapped: base64.StdEncoding.EncodeToString(wrapped),
			Ts:      1,
		}},
	}
	vault := core.NewEmptyVault()
	vault.Items = append(vault.Items, core.PasswordItem{
		ID: "keep-me", Type: "password", Title: "老库条目", URL: "https://example.com",
		Username: "alice", Password: "pw",
	})
	plain, err := json.Marshal(vault)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := core.EncodeEnvelopeV2(hdr, dek, plain)
	if err != nil {
		t.Fatalf("打包失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, blob, 0600); err != nil {
		t.Fatal(err)
	}
}

// 用主密码解锁老库时，应把密码槽从 t=1/64MiB 就地升到 t=3/128MiB：
// 数据不动、DEK 不变、主密码照旧可用，并且升级前留了备份。
func TestUnlockUpgradesLegacyKDFParams(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := NewApp()
	app.setListenAddr("127.0.0.1:0") // 别抢真机上的 4848
	app.server.Stop()

	writeLegacyKDFVault(t, app.vaultPath, "old-master-pw")
	before, err := os.ReadFile(app.vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	hdrBefore, _, err := core.PeekEnvelopeHeader(before)
	if err != nil {
		t.Fatal(err)
	}
	if hdrBefore.Slots[0].KDF != core.LegacyKDFName {
		t.Fatalf("前置条件不满足，槽参数应为旧值，实际 %q", hdrBefore.Slots[0].KDF)
	}

	if err := app.UnlockVault("old-master-pw"); err != nil {
		t.Fatalf("老库解锁失败: %v", err)
	}

	items, err := app.GetPasswords()
	if err != nil {
		t.Fatalf("读取条目失败: %v", err)
	}
	if len(items) != 1 || items[0].ID != "keep-me" {
		t.Fatalf("升级不应改动数据，实际 %d 条", len(items))
	}
	if !app.VerifyMasterPassword("old-master-pw") {
		t.Fatal("升级后主密码必须仍然有效")
	}

	after, err := os.ReadFile(app.vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	hdrAfter, _, err := core.PeekEnvelopeHeader(after)
	if err != nil {
		t.Fatal(err)
	}
	if got := hdrAfter.Slots[0].KDF; got != core.KDFName {
		t.Fatalf("解锁后槽参数应升级为 %q，实际 %q", core.KDFName, got)
	}
	if hdrAfter.VaultID != hdrBefore.VaultID {
		t.Fatal("升级不应改变库标识")
	}

	// 升级前要留一份可回退的备份
	backups, _ := filepath.Glob(app.vaultPath + ".bak.kdf-*")
	if len(backups) == 0 {
		t.Fatal("升级前应留下 .bak.kdf-* 备份")
	}
	restored, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.OpenVaultKey(restored, "old-master-pw"); err != nil {
		t.Fatalf("备份文件应仍可用原主密码打开: %v", err)
	}
}

// 新库直接用当前参数，不该触发升级流程（也就不该产生备份文件）。
func TestNewVaultUsesCurrentKDFWithoutBackup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := NewApp()
	app.setListenAddr("127.0.0.1:0")
	app.server.Stop()

	if err := app.InitVault("brand-new-pw"); err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	if !app.vaultKey.KDFUpToDate() {
		t.Fatal("新库应使用当前 KDF 参数")
	}
	if backups, _ := filepath.Glob(app.vaultPath + ".bak.kdf-*"); len(backups) != 0 {
		t.Fatalf("新库不该产生 KDF 备份，实际 %v", backups)
	}

	app.Lock()
	if err := app.UnlockVault("brand-new-pw"); err != nil {
		t.Fatalf("重新解锁失败: %v", err)
	}
	if backups, _ := filepath.Glob(app.vaultPath + ".bak.kdf-*"); len(backups) != 0 {
		t.Fatalf("已是最新参数时不该再备份，实际 %v", backups)
	}
}

// ---- 来自 trash_twin_test.go ----
// 删除之后再保存同一份凭据（浏览器扩展自动保存 / CSV 导入）不能造副本：
// 否则「回收站里留着旧墓碑 + 全部项目里冒出新条目」，用户看到的就是
// 「已经删掉的条目又出现在全部项目里」。应当复活旧条目并合并新数据。
func TestResaveAfterDeleteRevivesTombstone(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://revive.example.com", "carol", "old-pw")

	live, err := app.GetPasswords()
	if err != nil || len(live) != 1 {
		t.Fatalf("初始应有 1 条: %v %d", err, len(live))
	}
	id := live[0].ID
	if err := app.DeletePassword(id); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	// 扩展再次保存（不带 ID，等于「这条凭据又在站点上用了一次」）
	if err := app.AddPassword(core.PasswordItem{
		Type: "password", Title: "Revive", URL: "https://revive.example.com", Username: "carol", Password: "new-pw",
	}); err != nil {
		t.Fatalf("再次保存失败: %v", err)
	}

	live2, _ := app.GetPasswords()
	dead, _ := app.GetDeletedItems()
	if len(live2) != 1 {
		t.Fatalf("应只有 1 条存活条目，实际 %d 条（说明造了副本）", len(live2))
	}
	if len(dead) != 0 {
		t.Fatalf("回收站应为空（旧条目已复活），实际 %d 条", len(dead))
	}
	if live2[0].ID != id {
		t.Fatalf("应复活原条目（ID 保持不变），实际 %s → %s", id[:8], live2[0].ID[:8])
	}
	if live2[0].Password != "new-pw" {
		t.Fatalf("复活时应合并新凭据，实际密码 %q", live2[0].Password)
	}
	if live2[0].DeletedAt != nil {
		t.Fatal("复活后不应再带删除标记")
	}
}

// 导入同样的凭据也要走复活路径，不能生成重复条目。
func TestImportRevivesTombstone(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://csv.example.com", "dave", "pw1")

	live, _ := app.GetPasswords()
	if err := app.DeletePassword(live[0].ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	csv := "title,url,username,password\nCSV,https://csv.example.com,dave,pw2\n"
	if _, err := app.ImportCSV(csv); err != nil {
		t.Fatalf("导入失败: %v", err)
	}

	live2, _ := app.GetPasswords()
	dead, _ := app.GetDeletedItems()
	if len(live2) != 1 || len(dead) != 0 {
		t.Fatalf("导入应复活旧条目：存活 %d 条、回收站 %d 条", len(live2), len(dead))
	}
	if live2[0].Password != "pw2" {
		t.Fatalf("应采用导入的密码，实际 %q", live2[0].Password)
	}
}

// 列表页一次拿到的两份数据必须来自同一份快照：
// 同一条目不能既在「全部项目」里、又在「回收站」里。
func TestGetLibrarySnapshotPartitions(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://keep.example.com", "alice", "pw1")
	addItem(t, app, "https://gone.example.com", "bob", "pw2")

	live, _ := app.GetPasswords()
	for _, it := range live {
		if it.Username == "bob" {
			if err := app.DeletePassword(it.ID); err != nil {
				t.Fatalf("删除失败: %v", err)
			}
		}
	}

	snap, err := app.GetLibrary()
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if len(snap.Items) != 1 || len(snap.Deleted) != 1 {
		t.Fatalf("快照应有 1 条存活、1 条回收站，实际 %d / %d", len(snap.Items), len(snap.Deleted))
	}
	if snap.Items[0].ID == snap.Deleted[0].ID {
		t.Fatal("同一条目不能同时出现在两份列表里")
	}
	if len(snap.TwinIDs) != 0 {
		t.Fatalf("没有副本时不该报告 twin：%v", snap.TwinIDs)
	}
}

// 历史遗留副本（旧版本已经删出来的重复条目）要被标记出来，界面才能提示用户。
func TestGetLibraryReportsLegacyTwin(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://dup.example.com", "erin", "pw1")

	app.mu.RLock()
	id := app.vault.VisibleItems()[0].ID
	app.mu.RUnlock()
	if err := app.DeletePassword(id); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	// 绕过复活逻辑直接塞一条同身份的存活条目，模拟旧版本留下的副本
	app.mu.Lock()
	app.vault.ApplyCreate(core.PasswordItem{
		Type: "password", Title: "dup", URL: "https://dup.example.com", Username: "erin",
		Password: "pw1", CreatedAt: time.Now().UnixMilli(),
	}, core.SourceImport, "test-device", time.Now().UnixMilli())
	app.mu.Unlock()

	snap, err := app.GetLibrary()
	if err != nil {
		t.Fatalf("读取快照失败: %v", err)
	}
	if len(snap.Items) != 1 || len(snap.Deleted) != 1 {
		t.Fatalf("构造失败：存活 %d 条、回收站 %d 条", len(snap.Items), len(snap.Deleted))
	}
	if len(snap.TwinIDs) != 1 || snap.TwinIDs[0] != snap.Deleted[0].ID {
		t.Fatalf("应标记出回收站里的副本，实际 %v", snap.TwinIDs)
	}
}

// 扩展带着原 ID 回来（更新已知条目）时，也要复活回收站里的那条，而不是新造一条。
func TestResaveWithSameIDRevivesTombstone(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://byid.example.com", "henry", "pw1")

	live, _ := app.GetPasswords()
	id := live[0].ID
	if err := app.DeletePassword(id); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	if err := app.AddPassword(core.PasswordItem{
		ID: id, Type: "password", Title: "byid", URL: "https://byid.example.com", Username: "henry", Password: "pw2",
	}); err != nil {
		t.Fatalf("再次保存失败: %v", err)
	}

	live2, _ := app.GetPasswords()
	dead, _ := app.GetDeletedItems()
	if len(live2) != 1 || len(dead) != 0 || live2[0].ID != id {
		t.Fatalf("应复活原条目：存活 %d 条、回收站 %d 条", len(live2), len(dead))
	}
	if live2[0].Password != "pw2" {
		t.Fatalf("应采用新密码，实际 %q", live2[0].Password)
	}
}

// 已有历史副本（回收站一条 + 全部项目一条）时，带原 ID 的保存不能直接报错，
// 而要合并到活条目上 —— 否则扩展保存会失败并进重试队列。
func TestResaveWithDupTwinMergesIntoLive(t *testing.T) {
	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://twin.example.com", "ivan", "pw1")

	app.mu.RLock()
	id := app.vault.VisibleItems()[0].ID
	app.mu.RUnlock()
	if err := app.DeletePassword(id); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	// 造一条遗留副本（旧版本会这样：删除后又新建了一条同身份条目）
	app.mu.Lock()
	app.vault.ApplyCreate(core.PasswordItem{
		Type: "password", Title: "twin", URL: "https://twin.example.com", Username: "ivan",
		Password: "pw1", CreatedAt: time.Now().UnixMilli(),
	}, core.SourceImport, "test-device", time.Now().UnixMilli())
	app.mu.Unlock()

	if err := app.AddPassword(core.PasswordItem{
		ID: id, Type: "password", Title: "twin", URL: "https://twin.example.com", Username: "ivan", Password: "pw3",
	}); err != nil {
		t.Fatalf("带 ID 的保存不应失败: %v", err)
	}

	live, _ := app.GetPasswords()
	dead, _ := app.GetDeletedItems()
	if len(live) != 1 || len(dead) != 1 {
		t.Fatalf("应保持 1 条存活、1 条墓碑，实际 %d / %d", len(live), len(dead))
	}
	if live[0].Password != "pw3" {
		t.Fatalf("新密码应合并到活条目上，实际 %q", live[0].Password)
	}
}
