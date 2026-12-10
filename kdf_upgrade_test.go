package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"localpass/core"
)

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
