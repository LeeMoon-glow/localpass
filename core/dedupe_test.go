package core

import (
	"os"
	"path/filepath"
	"testing"
)

// 同 ID 出现多条时，加载要收敛成一条 —— 否则界面列表 key 冲突，
// React 会把「回收站里的行」遗留在「全部项目」里（切换栏目不清除）。
func TestVaultFromKeyDedupesDuplicateIDs(t *testing.T) {
	k, err := NewVaultKey("pw")
	if err != nil {
		t.Fatal(err)
	}
	ts := int64(5000)
	v := NewEmptyVault()
	v.Items = append(v.Items,
		PasswordItem{ID: "dup", Type: "password", Title: "占位", Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
		PasswordItem{ID: "dup", Type: "password", Title: "占位", Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
		PasswordItem{ID: "ok", Type: "password", Title: "正常", URL: "https://ok.example.com", Username: "u", Password: "p", Version: 1, CreatedAt: ts, UpdatedAt: ts},
	)

	dir := t.TempDir()
	path := filepath.Join(dir, "vault.dat")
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
	if len(got.Items) != 2 {
		t.Fatalf("同 ID 应收敛成一条（共 2 条），实际 %d 条", len(got.Items))
	}
	ids := map[string]int{}
	for _, it := range got.Items {
		ids[it.ID]++
	}
	if ids["dup"] != 1 {
		t.Fatalf("重复 ID 应只剩 1 条，实际 %d 条", ids["dup"])
	}
}

// v1 的 DeletedIDs 里同一个 ID 出现多次时，迁移只应造一条占位墓碑。
func TestMigrateDedupesDeletedIDs(t *testing.T) {
	v := &Vault{SchemaVersion: 0, Items: []PasswordItem{}, DeletedIDs: []string{"gone", "gone", "other"}}
	migrateV1ToV2(v)

	count := map[string]int{}
	for _, it := range v.Items {
		count[it.ID]++
	}
	if count["gone"] != 1 {
		t.Fatalf("同一 ID 应只迁移出 1 条，实际 %d 条", count["gone"])
	}
	if count["other"] != 1 {
		t.Fatalf("其它 ID 应各 1 条，实际 %d 条", count["other"])
	}
	if n := len(v.DeletedItems()); n != 2 {
		t.Fatalf("回收站应有 2 条占位记录，实际 %d 条", n)
	}
}

// dedupeItemIDs 不该在无重复时改动数据。
func TestDedupeItemIDsKeepsUnique(t *testing.T) {
	v := NewEmptyVault()
	v.Items = append(v.Items,
		PasswordItem{ID: "a", Type: "password", Title: "A", Version: 1},
		PasswordItem{ID: "b", Type: "password", Title: "B", Version: 1},
	)
	if dedupeItemIDs(v) {
		t.Fatal("没有重复 ID 时不应报告改动")
	}
	if len(v.Items) != 2 {
		t.Fatalf("条目数不应变化，实际 %d", len(v.Items))
	}
}

// 本地自带重复 ID 时，合并结果也必须无重复（否则重复会顺同步通道传播）。
func TestMergeVaultsDedupesDuplicateIDs(t *testing.T) {
	ts := int64(1000)
	local := NewEmptyVault()
	local.Items = append(local.Items,
		PasswordItem{ID: "dup", Type: "password", Title: "占位", Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
		PasswordItem{ID: "dup", Type: "password", Title: "占位", Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
	)
	remote := NewEmptyVault()
	merged := MergeVaults(local, remote, "dev", 2000)

	count := map[string]int{}
	for _, it := range merged.Items {
		count[it.ID]++
	}
	if count["dup"] != 1 {
		t.Fatalf("合并后重复 ID 应只剩 1 条，实际 %d 条", count["dup"])
	}
}
