//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// launchInstaller 唤起安装程序的系统默认处理方式（非 Windows 平台）。
func launchInstaller(path string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		// dmg 挂载后会弹出包含 .app 的窗口，用户拖进「应用程序」即完成
		cmd = exec.Command("open", path)
	default:
		// deb 需要 apt/dpkg 且通常要密码，这里只定位到文件让用户自己处理
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}
