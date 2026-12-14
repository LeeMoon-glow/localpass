//go:build windows

// Package svcproc 是后台服务进程的平台差异封装：探活、终止、以服务模式拉起。
package svcproc

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// processAlive 通过 OpenProcess 判断进程是否存在。
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	const stillActive = 259 // STILL_ACTIVE
	return code == stillActive
}

// terminateProcess Windows 没有 SIGTERM，直接结束进程（服务模式不写盘，代价可接受）。
func Terminate(p *os.Process) error {
	return p.Kill()
}

// spawnServiceProcess 用 DETACHED_PROCESS 启动后台服务：没有控制台窗口，
// 也不挂在界面的控制台上，界面退出后它继续运行。
func Spawn(exe, addr, logPath string) (*os.Process, error) {
	args := []string{"--service", "--keyring"}
	if addr != "" {
		args = append(args, "--addr", addr)
	}
	if logPath != "" {
		args = append(args, "--log", logPath)
	}

	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("无法启动 %s：%w", exe, err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process, nil
}
