package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 自启配置只做「文件层」验证：真跑 launchctl 会在测试机上留下真实任务。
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

func TestParseCLI(t *testing.T) {
	a := parseCLI([]string{"-psn_0_123456", "--service", "--no-keyring", "--addr", "127.0.0.1:9999",
		"--sync-every=30m", "--idle-lock", "600", "--log=-"})
	if !a.Service {
		t.Error("--service 未识别")
	}
	if a.UseKeyring {
		t.Error("--no-keyring 未生效")
	}
	if a.Addr != "127.0.0.1:9999" {
		t.Errorf("--addr 解析错误: %q", a.Addr)
	}
	if a.SyncEvery != 30*time.Minute {
		t.Errorf("--sync-every 解析错误: %v", a.SyncEvery)
	}
	if a.IdleLock != 600*time.Second {
		t.Errorf("--idle-lock 纯数字应按秒解析: %v", a.IdleLock)
	}
	if a.LogFile != "-" {
		t.Errorf("--log 解析错误: %q", a.LogFile)
	}
}

func TestParseCLIDefaultsAreGUI(t *testing.T) {
	a := parseCLI(nil)
	if a.Service || a.Status || a.Stop {
		t.Error("无参数时应启动 GUI")
	}
	if !a.UseKeyring {
		t.Error("钥匙串解锁应默认开启")
	}
	if a.SyncEvery != 15*time.Minute {
		t.Errorf("默认同步间隔应为 15m，实际 %v", a.SyncEvery)
	}
}

func TestServiceStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	if _, _, ok := readServiceState(); ok {
		t.Fatal("空目录不应报告服务在运行")
	}
	if err := writeServiceState(os.Getpid(), "127.0.0.1:4848"); err != nil {
		t.Fatalf("写状态文件失败: %v", err)
	}
	// 当前进程等于 pid 文件中记录的 pid 时视为「不是常驻服务」，避免自己探测自己
	if _, _, ok := readServiceState(); ok {
		t.Error("当前进程自身不应被认作后台服务")
	}
	removeServiceState()
	if _, err := os.Stat(filepath.Join(dir, ".localpass", servicePidName)); !os.IsNotExist(err) {
		t.Error("状态文件未被清理")
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[int64]string{
		0:    "0 秒",
		59:   "59 秒",
		90:   "1 分 30 秒",
		3700: "1 小时 1 分",
	}
	for sec, want := range cases {
		if got := humanDuration(time.Duration(sec) * time.Second); got != want {
			t.Errorf("humanDuration(%d) = %q, want %q", sec, got, want)
		}
	}
}

// 自启开关的读写闭环：startNow=false 只落文件，不会真的拉起进程。
func TestApplyAutoStartToggle(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 验证 LaunchAgent 路径")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := applyAutoStart(true, "/Applications/localpass", []string{"--service"}, false); err != nil {
		t.Fatalf("开启自启失败: %v", err)
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", autoStartLabel+".plist")
	if _, err := os.Stat(plist); err != nil {
		t.Fatalf("plist 未生成: %v", err)
	}
	if err := applyAutoStart(false, "/Applications/localpass", []string{"--service"}, false); err != nil {
		t.Fatalf("关闭自启失败: %v", err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Error("plist 未被删除")
	}
}
