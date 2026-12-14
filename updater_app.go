package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"localpass/core"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// 更新检查的 App 侧接线：
//   - 导出给界面调用的三个方法（查询 / 强制查询 / 下载安装包）；
//   - 启动后台自动检查，发现新版本通过事件与系统通知告知用户。
//
// 不做静默自替换安装：macOS 在没有有效签名的前提下替换正在运行的 .app 很容易
// 把应用弄成「已损坏」，Windows NSIS 与 Linux deb 也都需要用户交互或管理员权限。
// 因此自动更新的落点是「把校验过的安装包下到下载目录并唤起它」。

// updateMu 保护 lastNotified：同一次运行里只对同一个版本提醒一次。
var (
	updateMu         sync.Mutex
	lastNotifiedVer  string
	updateCheckDelay = 8 * time.Second
)

// GetUpdateInfo 返回已有结果（首次调用会真的查一次，之后 10 分钟内走缓存）。
func (a *App) GetUpdateInfo() core.UpdateInfo {
	return a.updater.Check(false)
}

// CheckForUpdate 供「检查更新」按钮使用；force 为 true 时绕过缓存。
func (a *App) CheckForUpdate(force bool) core.UpdateInfo {
	return a.updater.Check(force)
}

// DownloadUpdate 下载当前平台安装包到下载目录，并唤起安装程序。
func (a *App) DownloadUpdate() (core.UpdateDownload, error) {
	info := a.updater.Check(false)
	if info.Error != "" {
		// 查不到就不能下：把原因原样带出去，别让用户对着「已是最新版本」发愣
		return core.UpdateDownload{}, fmt.Errorf("检查更新失败：%s", info.Error)
	}
	if !info.HasUpdate {
		return core.UpdateDownload{}, fmt.Errorf("当前已是最新版本")
	}

	dir, err := updateDownloadDir()
	if err != nil {
		return core.UpdateDownload{}, err
	}

	// 安装包十几 MB，慢网要下几分钟：把进度推给界面，别让按钮一直转圈没反馈
	if ctx := a.ctx; ctx != nil {
		a.updater.OnProgress = func(received, total int64) {
			wailsRuntime.EventsEmit(ctx, "update:progress", updateProgress{Received: received, Total: total})
		}
		defer func() { a.updater.OnProgress = nil }()
	}

	out, err := a.updater.Download(info, dir)
	if err != nil {
		return core.UpdateDownload{}, err
	}
	launchInstaller(out.Path)
	return out, nil
}

// updateProgress 是推给界面的下载进度（字段名与前端一致）。
type updateProgress struct {
	Received int64 `json:"received"`
	Total    int64 `json:"total"`
}

// updateDownloadDir 优先用系统「下载」目录，失败回落到应用数据目录。
func updateDownloadDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads", "LocalPass-Update")
	return dir, nil
}

// launchInstaller 唤起安装程序的系统默认处理方式。
//
// 只「打开」，不静默安装：把是否安装、何时重启的决定权留给用户。
func launchInstaller(path string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		// dmg 挂载后会弹出包含 .app 的窗口，用户拖进「应用程序」即完成
		cmd = exec.Command("open", path)
	case "windows":
		// 空标题参数不能省：`start "路径"` 会把路径当成窗口标题
		cmd = exec.Command("cmd", "/c", "start", "", path)
	default:
		// deb 需要 apt/dpkg 且通常要密码，这里只定位到文件让用户自己处理
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}

// startUpdateCheck 启动后台自动检查（一次，延迟执行）。
//
// 延迟是为了不跟解锁、首次同步抢资源；服务模式下没有窗口，静默即可。
func (a *App) startUpdateCheck() {
	if core.UpdateCheckDisabled() {
		return
	}
	ctx := a.ctx
	if ctx == nil {
		// 服务模式没有界面，提醒无处可去：不查、也不占网络配额
		return
	}
	go func() {
		select {
		case <-time.After(updateCheckDelay):
		case <-ctx.Done():
			return
		}
		info := a.updater.Check(false)
		if !info.HasUpdate {
			return
		}
		a.announceUpdate(info)
	}()
}

// markNotified 判断这个版本是否该提醒，并记下「已提醒」。
//
// 抽成独立函数是为了能测：提醒本身依赖 Wails 运行时，测不了；
// 「同一版本只提醒一次」这条规则必须能测。
func markNotified(ver string) bool {
	if ver == "" {
		return false
	}
	updateMu.Lock()
	defer updateMu.Unlock()
	if lastNotifiedVer == ver {
		return false
	}
	lastNotifiedVer = ver
	return true
}

// announceUpdate 把「有新版本」变成用户看得见的提醒，同一版本只提醒一次。
func (a *App) announceUpdate(info core.UpdateInfo) {
	if !markNotified(info.Latest) {
		return
	}

	ctx := a.ctx
	if ctx == nil {
		return
	}
	defer func() { _ = recover() }()

	// 界面收到后弹 toast 并在设置页显示入口
	wailsRuntime.EventsEmit(ctx, "update:available", info)
	_ = wailsRuntime.SendNotification(ctx, wailsRuntime.NotificationOptions{
		ID:    "localpass-update",
		Title: "LocalPass 有新版本",
		Body:  fmt.Sprintf("%s 已发布（当前 %s）。打开设置可查看并下载。", info.Latest, info.Current),
	})
}
