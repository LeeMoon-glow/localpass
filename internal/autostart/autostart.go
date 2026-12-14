// Package autostart 注册/移除「登录时以服务模式启动」的自启项。
//
// 三个平台都用用户级方式，不需要管理员权限：
//   - macOS  ~/Library/LaunchAgents/cn.localpass.agent.plist（launchd）
//   - Windows HKCU\...\CurrentVersion\Run
//   - Linux  ~/.config/autostart/localpass-agent.desktop（XDG autostart）
package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// 开机自启：各平台都用「用户级、无需管理员权限」的方式注册。
//
//   - macOS：~/Library/LaunchAgents/cn.localpass.agent.plist（launchd）
//   - Windows：HKCU\...\CurrentVersion\Run
//   - Linux：~/.config/autostart/localpass-agent.desktop（XDG autostart）
//
// 自启一律以「服务模式」启动（--service），不弹窗口、不加载 WebView，
// 这样登录后浏览器扩展就能直接工作，且常驻内存只有十几 MB。

const (
	autoStartLabel  = "cn.localpass.agent"
	winRunKey       = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	winRunValueName = "LocalPass"
)

func Supported() bool {
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
		return true
	}
	return false
}

// Apply 注册或移除开机自启项。enable=false 时忽略「本来就不存在」的错误。
//
// startNow 为 true 时（macOS）额外用 launchctl bootstrap 立即拉起服务；
// 若本进程正占着 4848（GUI 已解锁），调用方应传 false —— 否则新进程抢不到端口只会白起一次。
func Apply(enable bool, exe string, args []string, startNow bool) error {
	switch runtime.GOOS {
	case "darwin":
		return applyLaunchAgent(enable, exe, args, startNow)
	case "windows":
		return applyWindowsRun(enable, exe, args)
	case "linux":
		return applyDesktopAutostart(enable, exe, args)
	default:
		return fmt.Errorf("当前平台（%s）不支持开机自启", runtime.GOOS)
	}
}

// ---- macOS ----

func launchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", autoStartLabel+".plist"), nil
}

func applyLaunchAgent(enable bool, exe string, args []string, startNow bool) error {
	path, err := launchAgentPath()
	if err != nil {
		return err
	}
	domainTarget := fmt.Sprintf("gui/%d/%s", os.Getuid(), autoStartLabel)
	domain := fmt.Sprintf("gui/%d", os.Getuid())

	if !enable {
		// 先卸载再删文件：顺序反了 launchd 会保留失效条目
		unloadLaunchAgent(domainTarget, path)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除自启配置失败: %w", err)
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 LaunchAgents 目录失败: %w", err)
	}

	home, _ := os.UserHomeDir()
	logPath := filepath.Join(home, ".localpass", "service.log")
	if err := writeLaunchAgentPlist(path, exe, args, logPath); err != nil {
		return err
	}

	// ~/Library/LaunchAgents 下的 plist 会在下次登录时自动加载，
	// 这里只在没人占用端口时顺手把服务现在拉起来（用户通常是「开启后立刻退出界面」）。
	if !startNow {
		return nil
	}
	unloadLaunchAgent(domainTarget, path)
	if out, err := exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); err != nil {
		// 老系统回退到 legacy 命令
		if out2, err2 := exec.Command("launchctl", "load", "-w", path).CombinedOutput(); err2 != nil {
			return fmt.Errorf("注册自启失败: %v %s", err2, strings.TrimSpace(string(out2)+string(out)))
		}
	}
	return nil
}

func unloadLaunchAgent(domainTarget, path string) {
	_ = exec.Command("launchctl", "bootout", domainTarget).Run()
	_ = exec.Command("launchctl", "unload", "-w", path).Run()
}

// writeLaunchAgentPlist 生成并写入 LaunchAgent 配置。
// 独立出来便于测试（不需要真的调用 launchctl）。
func writeLaunchAgentPlist(path, exe string, args []string, logPath string) error {
	var argv strings.Builder
	for _, a := range append([]string{exe}, args...) {
		fmt.Fprintf(&argv, "        <string>%s</string>\n", xmlEscape(a))
	}

	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
%s    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <false/>
    <key>ProcessType</key>
    <string>Background</string>
    <key>LowPriorityIO</key>
    <true/>
    <key>StandardOutPath</key>
    <string>%s</string>
    <key>StandardErrorPath</key>
    <string>%s</string>
</dict>
</plist>
`, autoStartLabel, argv.String(), xmlEscape(logPath), xmlEscape(logPath))

	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return fmt.Errorf("写入自启配置失败: %w", err)
	}
	return nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// ---- Windows ----

func applyWindowsRun(enable bool, exe string, args []string) error {
	if enable {
		cmdLine := `"` + exe + `"`
		if len(args) > 0 {
			cmdLine += " " + strings.Join(args, " ")
		}
		out, err := exec.Command("reg", "add", winRunKey, "/v", winRunValueName,
			"/t", "REG_SZ", "/d", cmdLine, "/f").CombinedOutput()
		if err != nil {
			return fmt.Errorf("写入注册表失败: %v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	// 值不存在时 reg 会返回非 0，这里视为成功
	_ = exec.Command("reg", "delete", winRunKey, "/v", winRunValueName, "/f").Run()
	return nil
}

// ---- Linux ----

func linuxAutostartPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "autostart", "localpass-agent.desktop"), nil
}

func applyDesktopAutostart(enable bool, exe string, args []string) error {
	path, err := linuxAutostartPath()
	if err != nil {
		return err
	}
	if !enable {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除自启配置失败: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 autostart 目录失败: %w", err)
	}
	execLine := strings.TrimSpace(exe + " " + strings.Join(args, " "))
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=LocalPass 后台服务
Comment=LocalPass 本地密码服务（供浏览器扩展使用）
Exec=%s
Terminal=false
X-GNOME-Autostart-enabled=true
NoDisplay=true
`, execLine)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入自启配置失败: %w", err)
	}
	return nil
}
