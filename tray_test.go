package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// 托盘图标就是应用图标本身：macOS/Linux 用 64×64 的 PNG 派生版，Windows 用现成的 .ico。
// 这两条断言能挡住「embed 路径写错导致图标为空」和「把 PNG 传到 Windows」这类问题。
func TestTrayIconReusesAppIcon(t *testing.T) {
	png := trayIconFor("darwin")
	if len(png) < 24 || !bytes.Equal(png[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		t.Fatalf("macOS 托盘图标不是有效 PNG（%d 字节）", len(png))
	}
	// PNG 的 IHDR 紧跟在 8 字节签名 + 4 字节长度 + 4 字节类型之后
	w := binary.BigEndian.Uint32(png[16:20])
	h := binary.BigEndian.Uint32(png[20:24])
	if w != 64 || h != 64 {
		t.Fatalf("托盘 PNG 应为 64×64，实际 %d×%d", w, h)
	}

	ico := trayIconFor("windows")
	if len(ico) < 6 || ico[0] != 0 || ico[1] != 0 || ico[2] != 1 || ico[3] != 0 {
		t.Fatalf("Windows 托盘图标不是 ICO（%d 字节）", len(ico))
	}

	if bytes.Equal(png, ico) {
		t.Fatal("两个平台不应拿到同一份图标字节")
	}
	if trayIconFor("linux") == nil || len(trayIconFor("linux")) == 0 {
		t.Fatal("Linux 应复用 PNG 图标")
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
