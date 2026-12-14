package autostart

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteLaunchAgentPlist(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 使用 LaunchAgent")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cn.localpass.agent.plist")
	logPath := filepath.Join(dir, "service.log")

	exe := "/Applications/LocalPass & Co.app/Contents/MacOS/localpass"
	if err := writeLaunchAgentPlist(path, exe, []string{"--service"}, logPath); err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	body := string(raw)

	for _, want := range []string{
		"<string>" + autoStartLabel + "</string>",
		"--service",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
		logPath,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("plist 缺少 %q", want)
		}
	}
	// 路径里的 & 必须转义，否则 plist 解析失败
	if strings.Contains(body, "& Co") {
		t.Error("可执行路径未被 XML 转义")
	}
	if !strings.Contains(body, "&amp; Co") {
		t.Error("期望 & 被转义为 &amp;")
	}
}

func TestApplyAutoStartToggle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 验证 LaunchAgent 路径")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := Apply(true, "/Applications/localpass", []string{"--service"}, false); err != nil {
		t.Fatalf("开启自启失败: %v", err)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", autoStartLabel+".plist")
	if _, err := os.Stat(plist); err != nil {
		t.Fatalf("plist 未生成: %v", err)
	}
	if err := Apply(false, "/Applications/localpass", []string{"--service"}, false); err != nil {
		t.Fatalf("关闭自启失败: %v", err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Error("plist 未被删除")
	}
}
