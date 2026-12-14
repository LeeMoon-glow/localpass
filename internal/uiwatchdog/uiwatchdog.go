// Package uiwatchdog 处理 macOS 上「界面卡死但进程还活着」的自救。
//
// 成因在 WebKit 内部（DisplayLink 锁序竞争），应用改不了，唯一出路是重启进程，
// 所以这里只做「检测 + 自救」。仅 darwin 需要，其余平台调 Start 也安全。
package uiwatchdog

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// macOS 上「界面卡死但进程还活着」的已知成因：WebKit 的 DisplayLink 锁序竞争。
//
// 显示器配置变化（插拔外接屏、改分辨率/刷新率、合盖唤醒、显示器休眠）时，
// AppKit 会对每个窗口做 _adjustWindowToScreen → WebPageProxy::windowScreenDidChange：
//
//	主线程：DisplayLink::removeClient        → 等 WTF 锁
//	CVDisplayLink 线程：displayLinkCallback → CVDisplayLink::stop() → 持锁阻塞
//
// 两边互等，主线程永久 park：Go 侧、前端 JS 都还活着，但窗口不再重绘、不响应输入。
// 这层在 WebKit 内部，应用改不了，唯一出路是重启进程 —— 所以这里只做「检测 + 自救」。
const (
	uiProbeInterval = 5 * time.Second // 探测间隔
	uiProbeTimeout  = 3 * time.Second // 单次探测容忍上限（正常应 < 10ms）
	uiHangThreshold = 2               // 连续几次超时判定为卡死
)

// hangDetector 连续观察探测结果，判定主线程是否真的卡死。
// 单独拆出来是为了可测：一次超时可能只是瞬时繁忙，必须连续多次才动手。
type hangDetector struct {
	threshold int
	misses    int
}

// observe 传入一次探测结果，返回是否已判定为卡死。
func (d *hangDetector) observe(healthy bool) bool {
	if healthy {
		d.misses = 0
		return false
	}
	d.misses++
	return d.misses >= d.threshold
}

// startUIWatchdog 启动主线程看门狗（仅在 macOS 有意义）。
//
// 判定卡死后：写一条日志（~/.localpass/ui-hang.log），然后重启自身。
// 数据不会丢：所有写入都是即时落盘的。
// 设 LOCALPASS_NO_UI_WATCHDOG=1 可关闭（调试用）。
// Start 启动主线程看门狗。logDir 用于写卡死日志（一般为 ~/.localpass）。
// 设 LOCALPASS_NO_UI_WATCHDOG=1 可关闭（调试用）。
func Start(ctx context.Context, logDir string) {
	if ctx == nil || os.Getenv("LOCALPASS_NO_UI_WATCHDOG") != "" {
		return
	}
	go func() {
		d := &hangDetector{threshold: uiHangThreshold}
		for {
			time.Sleep(uiProbeInterval)
			if !d.observe(probeMainThread(ctx)) {
				continue
			}
			logHang(logDir)
			restartSelf()
			return
		}
	}()
}

// probeMainThread 调一个必须由主线程执行的 Wails API，超时即认为主线程卡死。
//
// WindowGetPosition 只读、无副作用，走同步 IPC 到主线程；主线程被 WebKit 锁住时
// 它不会返回。超时后那个 goroutine 会一直挂着 —— 我们紧接着就重启，无需回收。
func probeMainThread(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		defer func() { _ = recover() }()
		wailsRuntime.WindowGetPosition(ctx)
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(uiProbeTimeout):
		return false
	}
}

// logUIHang 记录卡死事件，便于事后确认（同时给出重启动作，用户不必猜）。
func logHang(logDir string) {
	path := filepath.Join(logDir, "ui-hang.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s 主线程超过 %s 无响应（连续 %d 次探测失败），自动重启。\n",
		time.Now().Format("2006-01-02 15:04:05"), uiProbeInterval, uiHangThreshold)
}

// restartSelf 重新拉起自身并退出当前进程。
//
// 界面已经彻底不可用，重启是唯一起作用的手段。但不能直接 Start 新进程：
// 旧进程还持着 Wails 的单实例锁，新实例启动时会被判定为「第二实例」而退出，
// 随后旧进程也退出 —— 结果是应用彻底消失。所以留一个守护脚本，
// 等本进程完全退出（锁释放）后再拉起。
func restartSelf() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	script := `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; exec "$2"`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", strconv.Itoa(os.Getpid()), exe)
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		return
	}
	os.Exit(0)
}
