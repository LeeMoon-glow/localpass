//go:build !windows

// Package svcproc 是后台服务进程的平台差异封装：探活、终止、以服务模式拉起。
package svcproc

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// processAlive 判断 pid 对应进程是否仍存在（信号 0 只做权限/存在性检查）。
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		// EPERM 表示进程存在但属于其它用户
		return err == syscall.EPERM
	}
	return true
}

// terminateProcess 发送 SIGTERM，让后台服务走优雅退出流程。
func Terminate(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

// spawnServiceProcess 以独立会话启动后台服务：Setsid 让子进程脱离当前会话与进程组，
// 界面退出（哪怕是 Cmd+Q 或崩溃）都不会把它带走。
//
// 子进程的 stdout/stderr 交给 os/exec 默认的 /dev/null —— 服务自己按 --log 写文件，
// 不需要继承界面的终端句柄（界面的句柄关掉后子进程写日志会失败）。
func Spawn(exe, addr, logPath string) (*os.Process, error) {
	args := []string{"--service", "--keyring"}
	if addr != "" {
		args = append(args, "--addr", addr)
	}
	if logPath != "" {
		args = append(args, "--log", logPath)
	}

	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("无法启动 %s：%w", exe, err)
	}
	// 回收子进程，避免界面进程存活期间留下僵尸
	go func() { _ = cmd.Wait() }()
	return cmd.Process, nil
}
