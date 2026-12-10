package core

import (
	"fmt"
	"testing"
)

// 物理删除必须能扛住同步：云端旧副本还在时，合并后不能把它带回来。
func TestPurgeSurvivesSync(t *testing.T) {
	ts := int64(1000)
	local := NewEmptyVault()
	local.Items = append(local.Items,
		PasswordItem{ID: "keep", Type: "password", Title: "正常", URL: "https://k.example.com", Username: "u", Password: "p", Version: 1, CreatedAt: ts, UpdatedAt: ts},
		PasswordItem{ID: "ph", Type: "password", Title: LegacyTombstoneTitle, Version: 1, CreatedAt: ts, UpdatedAt: ts, DeletedAt: &ts},
	)
	// 云端还是清理之前的那份
	remote := NewEmptyVault()
	remote.Items = append(remote.Items, local.Items...)

	if n := local.PurgeLegacyPhantoms(SourceUI, "dev", 2000); n != 1 {
		t.Fatalf("应清掉 1 条，实际 %d", n)
	}

	merged := MergeVaults(local, remote, "dev", 3000)
	for _, it := range merged.Items {
		if it.ID == "ph" {
			t.Fatal("占位记录被同步复活了")
		}
	}
	if len(merged.Items) != 1 {
		t.Fatalf("合并后应只剩 1 条，实际 %d", len(merged.Items))
	}
	if _, ok := merged.PurgedIDs["ph"]; !ok {
		t.Fatal("合并结果应保留「已清除」标记，否则上传后下次同步又会复活")
	}
	// 主密码库本身也应带上标记，供落盘
	if _, ok := local.PurgedIDs["ph"]; !ok {
		t.Fatal("本地应记下「已清除」标记")
	}
}

// 单条「彻底删除」也必须扛住同步（之前只有软删除墓碑，硬删会被并集带回来）。
func TestHardDeleteSurvivesSync(t *testing.T) {
	ts := int64(1000)
	local := NewEmptyVault()
	local.Items = append(local.Items,
		PasswordItem{ID: "gone", Type: "password", Title: "要彻底删的", URL: "https://g.example.com", Username: "u", Password: "p", Version: 1, CreatedAt: ts, UpdatedAt: ts},
	)
	remote := NewEmptyVault()
	remote.Items = append(remote.Items, local.Items...)

	if err := local.ApplyPurge("gone", SourceUI, "dev", 2000); err != nil {
		t.Fatalf("彻底删除失败: %v", err)
	}
	merged := MergeVaults(local, remote, "dev", 3000)
	if len(merged.Items) != 0 {
		t.Fatalf("彻底删除的条目被同步复活了：合并后 %d 条", len(merged.Items))
	}
}

// 清除之后又有新改动的同 ID 条目视为重新使用，不能被标记误杀。
func TestPurgedIDReusableAfterLaterEdit(t *testing.T) {
	local := NewEmptyVault()
	local.recordPurge("x", 1000)

	remote := NewEmptyVault()
	remote.Items = append(remote.Items, PasswordItem{
		ID: "x", Type: "password", Title: "重新建的", URL: "https://x.example.com",
		Username: "u", Password: "p", Version: 2, CreatedAt: 1500, UpdatedAt: 2000,
		FieldTs: map[string]int64{FieldPassword: 2000, FieldTitle: 2000},
	})

	merged := MergeVaults(local, remote, "dev", 3000)
	found := false
	for _, it := range merged.Items {
		if it.ID == "x" {
			found = true
		}
	}
	if !found {
		t.Fatal("清除之后又编辑过的条目应保留，不该被标记拦住")
	}
	if _, ok := merged.PurgedIDs["x"]; ok {
		t.Fatal("条目保留后应清掉失效的标记")
	}
}

// 标记表要有上限，不能长期使用后无限增长。
func TestPurgedIDsBounded(t *testing.T) {
	v := NewEmptyVault()
	for i := 0; i < maxPurgedIDs+50; i++ {
		v.recordPurge(fmt.Sprintf("id-%d", i), int64(i+1))
	}
	if len(v.PurgedIDs) > maxPurgedIDs {
		t.Fatalf("标记数量应被裁剪到 %d，实际 %d", maxPurgedIDs, len(v.PurgedIDs))
	}
	// 最老的应被丢弃，最新的应保留
	if _, ok := v.PurgedIDs["id-0"]; ok {
		t.Fatal("最老的标记应被丢弃")
	}
	if _, ok := v.PurgedIDs[fmt.Sprintf("id-%d", maxPurgedIDs+49)]; !ok {
		t.Fatal("最新的标记应保留")
	}
}
