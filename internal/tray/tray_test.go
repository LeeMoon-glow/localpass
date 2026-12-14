package tray

import (
	"testing"
)

// 图标由调用方注入：这里验证「按平台选对那一份」，真图标的尺寸/格式在根包测。
func TestIconForSelectsByPlatform(t *testing.T) {
	icons := Icons{PNG: []byte("png-bytes"), ICO: []byte("ico-bytes")}
	for goos, want := range map[string]string{
		"darwin":  "png-bytes",
		"linux":   "png-bytes",
		"windows": "ico-bytes",
	} {
		if got := string(iconFor(goos, icons)); got != want {
			t.Errorf("iconFor(%q)=%q，期望 %q", goos, got, want)
		}
	}
	// 空图标时不能 panic（缺资源时托盘只应报错，不该崩）
	if got := iconFor("darwin", Icons{}); len(got) != 0 {
		t.Errorf("空图标应返回空字节，实际 %d", len(got))
	}
}

// 菜单文案与顺序是用户可见契约：先窗口、再锁定、最后退出（退出前有分隔线）。
func TestTrayMenuItemsOrder(t *testing.T) {
	if len(trayMenuItems) < 3 {
		t.Fatalf("托盘菜单至少要有 显示/锁定/退出，实际 %d 项", len(trayMenuItems))
	}

	wantIDs := []string{"show", "lock", "quit"}
	seen := map[string]bool{}
	for i, id := range wantIDs {
		if trayMenuItems[i].ID != id {
			t.Fatalf("第 %d 项应是 %q，实际 %q", i+1, id, trayMenuItems[i].ID)
		}
	}
	for _, it := range trayMenuItems {
		if it.Title == "" {
			t.Fatalf("菜单项 %q 文案为空", it.ID)
		}
		if it.Tooltip == "" {
			t.Fatalf("菜单项 %q 缺少提示文案", it.ID)
		}
		if seen[it.ID] {
			t.Fatalf("菜单项 ID 重复：%q", it.ID)
		}
		seen[it.ID] = true
	}
	if last := trayMenuItems[len(trayMenuItems)-1]; last.ID != "quit" {
		t.Fatalf("最后一项应是退出，实际 %q", last.ID)
	}
}
