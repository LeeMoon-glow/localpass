package core

import (
	"os"
	"testing"
)

// 幽灵墓碑（v1 DeletedIDs 迁移、无任何数据）不能被「恢复」成存活条目，
// 否则「全部项目」里会多出一行「(已删除·旧版本无快照)」。
func TestLegacyPhantomCannotBeRestored(t *testing.T) {
	v := &Vault{SchemaVersion: 0, Items: []PasswordItem{}, DeletedIDs: []string{"gone1"}}
	migrateV1ToV2(v)

	phantom := v.DeletedItems()[0]
	if !IsLegacyPhantom(phantom) {
		t.Fatalf("迁移出的条目应识别为幽灵墓碑: %+v", phantom)
	}
	if err := v.RestoreDeleted(phantom.ID, SourceUI, "dev", 9999); err == nil {
		t.Fatal("不应允许恢复幽灵墓碑")
	}
	if err := v.RestoreVersion(phantom.ID, 1, SourceRollback, "dev", 9999); err == nil {
		t.Fatal("不应允许回放幽灵墓碑")
	}
	if len(v.VisibleItems()) != 0 {
		t.Fatalf("恢复被拒后仍不应有存活条目，实际 %d", len(v.VisibleItems()))
	}
}

// 已经被「恢复」成存活的幽灵墓碑（历史遗留脏数据），加载时要自动纠回墓碑。
func TestVaultFromKeyHealsLivePhantom(t *testing.T) {
	k, err := NewVaultKey("pw")
	if err != nil {
		t.Fatal(err)
	}
	v := NewEmptyVault()
	// 模拟：幽灵墓碑被恢复后变成的存活条目（标题是占位符，没有任何数据）
	v.Items = append(v.Items, PasswordItem{
		ID: "phantom", Type: "password", Title: LegacyTombstoneTitle,
		IdentityKey: "password||", Version: 2, CreatedAt: 1000, UpdatedAt: 1000,
	})
	path := t.TempDir() + "/vault.dat"
	if err := SaveVault(path, k, v); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	got, err := VaultFromKey(k, blob)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.VisibleItems()); n != 0 {
		t.Fatalf("存活幽灵墓碑应被纠回墓碑，实际可见 %d 条", n)
	}
	if n := len(got.DeletedItems()); n != 1 {
		t.Fatalf("应落回回收站 1 条，实际 %d", n)
	}
}

// 有内容的条目即使标题碰巧相同，也不能被当成幽灵墓碑（防止误伤真实数据）。
func TestLegacyPhantomRequiresEmptyData(t *testing.T) {
	it := PasswordItem{Title: LegacyTombstoneTitle, URL: "https://real.example.com", Username: "u", Password: "p"}
	if IsLegacyPhantom(it) {
		t.Fatal("有数据的条目不应被判为幽灵墓碑")
	}
}

// 合并时幽灵墓碑不会被对方「复活」。
func TestMergeKeepsLegacyPhantomDeleted(t *testing.T) {
	ts := int64(1000)
	phantomLive := PasswordItem{
		ID: "phantom", Type: "password", Title: LegacyTombstoneTitle,
		IdentityKey: "password||", Version: 2, UpdatedAt: 9000,
	}
	phantomDead := phantomLive
	phantomDead.DeletedAt = &ts
	phantomDead.UpdatedAt = 9000

	other := &Vault{SchemaVersion: CurrentSchema, Items: []PasswordItem{phantomLive}}
	merged := MergeVaults(other, &Vault{SchemaVersion: CurrentSchema, Items: []PasswordItem{phantomDead}}, "dev", 9999)
	if len(merged.VisibleItems()) != 0 {
		t.Fatalf("幽灵墓碑不应被合并成存活条目，实际 %d 条", len(merged.VisibleItems()))
	}
}

// 批量清理：只擦掉占位墓碑，真实条目与普通墓碑都要保留；第二次调用应为 no-op。
func TestPurgeLegacyPhantoms(t *testing.T) {
	ts := int64(1000)
	v := NewEmptyVault()
	v.Items = append(v.Items,
		PasswordItem{ID: "live", Type: "password", Title: "正常条目", URL: "https://x.example.com", Username: "u", Password: "p", Version: 1, CreatedAt: ts, UpdatedAt: ts},
		PasswordItem{ID: "ph1", Type: "password", Title: LegacyTombstoneTitle, Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
		PasswordItem{ID: "ph2", Type: "password", Title: LegacyTombstoneTitle, Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
		PasswordItem{ID: "real-del", Type: "password", Title: "真的删掉的", URL: "https://y.example.com", Username: "u", Password: "p", Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
	)

	if n := v.PurgeLegacyPhantoms(SourceUI, "dev", 2000); n != 2 {
		t.Fatalf("应清掉 2 条占位记录，实际 %d", n)
	}
	if len(v.Items) != 2 {
		t.Fatalf("应剩 2 条（1 活 + 1 普通墓碑），实际 %d", len(v.Items))
	}
	for _, it := range v.Items {
		if it.ID == "ph1" || it.ID == "ph2" {
			t.Fatalf("占位记录未被清掉: %s", it.ID)
		}
	}
	if n := len(v.DeletedItems()); n != 1 || v.DeletedItems()[0].ID != "real-del" {
		t.Fatalf("普通墓碑应保留，实际回收站 %d 条", n)
	}

	if n := v.PurgeLegacyPhantoms(SourceUI, "dev", 3000); n != 0 {
		t.Fatalf("再次调用应无可清理项，实际 %d", n)
	}
}
