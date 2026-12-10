package main

import (
	"testing"
	"time"

	"localpass/core"
)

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
