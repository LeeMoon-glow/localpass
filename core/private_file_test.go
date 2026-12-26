package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveConfigUsesPrivateModeAndTightensExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	// 模拟历史遗留的 0644 配置文件
	if err := os.WriteFile(path, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(path, &Config{ExtensionToken: "test-token"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("config.json 权限应为 0600，实际 %04o", got)
	}
}

func TestAuditLogUsesPrivateMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.json")
	mgr := NewAuditManager(&Config{EnableAuditLog: true}, path)
	mgr.LogEvent("EXTENSION", "请求被拒绝", "/api/passwords", "DENIED", "probe")

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("audit.json 权限应为 0600，实际 %04o", got)
	}
}

func TestEnsurePrivateDirTightensExisting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vault")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o700 {
		t.Fatalf("目录权限应为 0700，实际 %04o", got)
	}
}
