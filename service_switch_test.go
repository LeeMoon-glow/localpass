//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// 切回界面模式：必须真的停掉后台进程、等它退出，再由界面进程接管本地端口。
// 用 sleep 冒充守护进程 —— 它和真实服务一样有 pid、能被 SIGTERM 终止。
func TestExitServiceModeTakesOverPort(t *testing.T) {
	app := newUnlockedApp(t, nil)

	cmd := exec.Command("sleep", "30") // 冒充后台服务进程
	if err := cmd.Start(); err != nil {
		t.Fatalf("无法启动替代进程: %v", err)
	}
	proc := cmd.Process
	// sleep 是测试进程的子进程：必须回收，否则它被杀掉后会变成僵尸，
	// kill(pid,0) 仍然成功，看起来像「一直没退出」。
	go func() { _ = cmd.Wait() }()
	defer func() { _ = proc.Kill() }()

	if err := writeServiceState(proc.Pid, "127.0.0.1:0"); err != nil {
		t.Fatalf("写状态文件失败: %v", err)
	}
	// 该机主可能真的开着 LocalPass：把「开了生物识别」置上，
	// 免得切回流程去删真实的钥匙串条目
	app.mu.Lock()
	app.config.EnableBiometrics = true
	app.mu.Unlock()

	if err := app.ExitServiceMode(); err != nil {
		t.Fatalf("停用服务模式失败: %v", err)
	}
	if processAlive(proc.Pid) {
		t.Fatalf("后台进程 %d 应已退出", proc.Pid)
	}
	if !app.server.Running() {
		t.Fatal("停用后本地接口应由界面进程接管")
	}
	if _, _, ok := readServiceState(); ok {
		t.Fatal("停用后状态文件应已清理")
	}
}

// 没有后台进程时，停用只是确保界面自己的服务在跑，不报错也不做多余的事。
func TestExitServiceModeWhenNoDaemon(t *testing.T) {
	app := newUnlockedApp(t, nil)
	// 用随机端口：这台机器上可能真的跑着 LocalPass，固定 4848 会撞车
	app.setListenAddr("127.0.0.1:0")
	if err := app.ExitServiceMode(); err != nil {
		t.Fatalf("无后台进程时不应失败: %v", err)
	}
	if !app.server.Running() {
		t.Fatal("应启动界面自己的本地接口")
	}
}

// 锁定时不能切到服务模式：后台进程要靠钥匙串里的 DEK 自动解锁，
// 此时既没有 DEK，也不该把空密钥写进钥匙串。
func TestEnterServiceModeRequiresUnlock(t *testing.T) {
	app := NewApp()
	err := app.EnterServiceMode()
	if err == nil || !strings.Contains(err.Error(), "解锁") {
		t.Fatalf("锁定时应提示先解锁，实际: %v", err)
	}
}

// 状态接口要能识别「守护进程在跑」：界面自己的 server 没启动，
// 也不能让设置页显示成「未启动」。
func TestServiceStatusDetectsDaemon(t *testing.T) {
	app := newUnlockedApp(t, nil)

	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("无法启动替代进程: %v", err)
	}
	proc := cmd.Process
	defer func() { _ = proc.Kill() }()

	if err := writeServiceState(proc.Pid, "127.0.0.1:4848"); err != nil {
		t.Fatalf("写状态文件失败: %v", err)
	}
	t.Cleanup(removeServiceState)

	st := app.GetServiceStatus()
	if st.ServicePID != proc.Pid {
		t.Fatalf("应识别出后台进程 %d，实际 %d", proc.Pid, st.ServicePID)
	}
	if st.ServiceAddr != "127.0.0.1:4848" {
		t.Fatalf("应带回后台进程监听地址，实际 %q", st.ServiceAddr)
	}
}

// 状态文件里的进程已经消失时，必须当成「没有后台服务」，否则界面会一直显示运行中。
func TestServiceStatusIgnoresStaleState(t *testing.T) {
	app := newUnlockedApp(t, nil)

	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("无法启动替代进程: %v", err)
	}
	proc := cmd.Process
	pid := proc.Pid
	_ = proc.Kill()
	_ = cmd.Wait()
	time.Sleep(50 * time.Millisecond)

	if err := writeServiceState(pid, "127.0.0.1:4848"); err != nil {
		t.Fatalf("写状态文件失败: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(mustStatePath(t)) })

	if st := app.GetServiceStatus(); st.ServicePID != 0 {
		t.Fatalf("已退出的进程不应被当成后台服务，实际 pid=%d", st.ServicePID)
	}
}

func mustStatePath(t *testing.T) string {
	t.Helper()
	p, err := serviceStatePath()
	if err != nil {
		t.Fatalf("取状态文件路径失败: %v", err)
	}
	return p
}
