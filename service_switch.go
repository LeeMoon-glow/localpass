package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"localpass/internal/svcproc"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/zalando/go-keyring"
)

// 一键切换「界面模式 ⇄ 服务模式」。
//
// 本地接口只能有一个监听者（127.0.0.1:4848），所以两个进程的交接顺序很关键：
//
//	切入：写钥匙串 → 让出自己的端口 → 拉起 --service → 探活成功才退出界面
//	切回：给守护进程发终止信号 → 等它退出、端口释放 → 自己的服务接管
//
// 顺序不能反：先拉守护进程再停自己的服务，守护进程会因为端口被占用直接退出，
// 探活失败时界面又已经把服务停了 —— 用户看到「切换失败」且扩展同时失效。
const (
	serviceStartTimeout = 8 * time.Second
	serviceStopTimeout  = 6 * time.Second
)

// EnterServiceMode 把扩展接口交给独立后台进程，并退出界面。
//
// 守护进程没有窗口、也不加载 WebView，只能靠系统钥匙串里的 DEK 解锁；
// 因此这里会先把当前密钥写进钥匙串（与「记住我」用的是同一个条目）。
func (a *App) EnterServiceMode() error {
	a.mu.RLock()
	unlocked := a.vaultKey != nil && a.vault != nil
	dek := append([]byte(nil), a.activeKey...)
	addr := a.configListenAddrLocked()
	a.mu.RUnlock()
	if !unlocked || len(dek) == 0 {
		return errors.New("密码库已锁定：请先解锁，再切换到服务模式")
	}
	if pid, _, ok := readServiceState(); ok {
		// 已经在跑：界面关掉即可，不必再拉一个（第二个进程会因端口占用退出）
		a.quitToServiceMode(pid)
		return nil
	}

	if err := keyring.Set(keyringService, keyringUser, hex.EncodeToString(dek)); err != nil {
		return fmt.Errorf("无法把密钥写入系统钥匙串（后台进程要靠它自动解锁）：%w", err)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位程序路径: %w", err)
	}

	// 先让出端口，否则子进程一定启动失败
	a.server.Stop()

	proc, err := svcproc.Spawn(exe, addr, filepath.Join(a.appDir, serviceLogName))
	if err != nil {
		a.startLocalServer() // 切不过去就把服务起回来，界面仍然可用
		return fmt.Errorf("启动后台服务失败：%w", err)
	}
	if err := waitServiceReady(proc.Pid, addr, serviceStartTimeout); err != nil {
		_ = svcproc.Terminate(proc)
		a.startLocalServer()
		// 服务起不来的原因（钥匙串取不到密钥、密码库被占用等）只写在它自己的日志里，
		// 用户又刚从界面切过来、没有终端可看 —— 直接把最后几行带进错误提示。
		if tail := tailFile(filepath.Join(a.appDir, serviceLogName), 400); tail != "" {
			return fmt.Errorf("后台服务启动后没有响应：%w（服务日志：%s）", err, tail)
		}
		return fmt.Errorf("后台服务启动后没有响应：%w", err)
	}
	a.quitToServiceMode(proc.Pid)
	return nil
}

// ExitServiceMode 停止后台进程，把本地接口交回当前界面。
func (a *App) ExitServiceMode() error {
	pid, addr, ok := readServiceState()
	if !ok {
		// 没有守护进程在跑，确保界面自己的服务已启动
		if err := startLocalServerRetry(a, addr, time.Second); err != nil {
			return err
		}
		return nil
	}

	if proc, err := os.FindProcess(pid); err == nil {
		if terr := svcproc.Terminate(proc); terr != nil {
			return fmt.Errorf("停止后台服务失败（pid=%d）：%w", pid, terr)
		}
	}
	if err := waitProcessGone(pid, serviceStopTimeout); err != nil {
		return err
	}
	removeServiceState()

	// 进程退出后端口可能还要一小会儿才真正释放
	if err := startLocalServerRetry(a, addr, 3*time.Second); err != nil {
		return fmt.Errorf("后台服务已停止，但本地接口未能接管：%w", err)
	}

	// 切换时写进去的 DEK 只服务于「后台自动解锁」。既没开生物识别、也不开机自启，
	// 就没有理由让它长期留在钥匙串里（下次切换会重新写入）。
	a.mu.RLock()
	keepKey := a.config != nil && (a.config.EnableBiometrics || a.config.AutoStart)
	a.mu.RUnlock()
	if !keepKey {
		_ = keyring.Delete(keyringService, keyringUser)
	}
	return nil
}

// quitToServiceMode 停掉界面自己的服务并退出应用（保留后台进程）。
func (a *App) quitToServiceMode(pid int) {
	fmt.Printf("[Service] 已切换到服务模式（pid=%d），界面即将退出\n", pid)
	a.mu.Lock()
	a.quitting = true
	a.mu.Unlock()
	a.server.Stop()
	if a.ctx == nil {
		return // 服务模式 / 测试环境没有窗口
	}
	go runtime.Quit(a.ctx)
}

// startLocalServerRetry 在超时时间内反复尝试监听：守护进程刚退出时端口可能还没释放。
func startLocalServerRetry(a *App, addr string, timeout time.Duration) error {
	if addr == "" {
		a.mu.RLock()
		addr = a.configListenAddrLocked()
		a.mu.RUnlock()
	}
	deadline := time.Now().Add(timeout)
	for {
		err := a.server.Start(addr)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("本地接口启动失败（%s）：%w", addr, err)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// waitServiceReady 等待守护进程真正开始服务，并确认监听者就是刚拉起的那个进程
// （端口可能被别的程序占着，光看 /api/status 有响应会误判）。
func waitServiceReady(pid int, addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		if cur, _, ok := readServiceState(); ok && (pid == 0 || cur == pid) {
			if _, err := probeService(addr); err == nil {
				return nil
			} else {
				last = err
			}
		} else {
			last = errors.New("后台进程未写入状态文件")
		}
		if time.Now().After(deadline) {
			if last == nil {
				last = errors.New("超时")
			}
			return last
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func waitProcessGone(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for svcproc.Alive(pid) {
		if time.Now().After(deadline) {
			return fmt.Errorf("后台服务（pid=%d）未在 %s 内退出", pid, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// tailFile 读取文件末尾最多 n 字节、取最后 3 行压成一行，用于把服务日志塞进错误提示。
func tailFile(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return ""
	}
	off := fi.Size() - n
	if off < 0 {
		off = 0
	}
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(string(buf), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			lines = append(lines, t)
		}
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return strings.Join(lines, " / ")
}
