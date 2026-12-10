package main

import (
	_ "embed"
	"log"
	"runtime"
	"sync"

	"fyne.io/systray"
)

// 托盘图标复用应用图标：
//   - macOS / Linux 用 build/trayicon.png（由 build/appicon.png 缩到 64×64，
//     macOS 状态栏会再缩到 16pt，用大图缩放比直接用 1024px 原图更干净）；
//   - Windows 直接复用安装包里那张多尺寸 build/windows/icon.ico。
//
// go:embed 需要目录里真的有这些文件，两者都是构建资源，随源码入库。
//
//go:embed build/trayicon.png
var trayIconPNG []byte

//go:embed build/windows/icon.ico
var trayIconICO []byte

// trayIconFor 按平台选图标字节。抽成函数是为了能在不启动 GUI 的情况下测。
func trayIconFor(goos string) []byte {
	if goos == "windows" {
		return trayIconICO
	}
	return trayIconPNG
}

// trayMenuItem 是托盘菜单的静态定义，抽出来便于校验文案与顺序。
type trayMenuItem struct {
	ID      string
	Title   string
	Tooltip string
}

// trayMenuItems 顺序即菜单里从上到下的顺序：先窗口，再锁定，最后才是退出。
var trayMenuItems = []trayMenuItem{
	{ID: "show", Title: "显示主窗口", Tooltip: "把 LocalPass 窗口叫回前台"},
	{ID: "lock", Title: "锁定密码库", Tooltip: "立即锁定并重新加载界面"},
	{ID: "quit", Title: "退出 LocalPass", Tooltip: "停止本地服务并退出进程"},
}

var trayOnce sync.Once

// startTray 挂上系统托盘。
//
// 用 RunWithExternalLoop 而不是 Run：托盘库默认会接管进程的事件循环
// （macOS 上是 [NSApp run]，Linux 上是自己的 DBus 循环），那会把 Wails 的窗口循环顶掉。
// 外部循环模式下它只负责注册状态栏条目，循环仍由 Wails 负责，
// 需要我们在主线程调用一次它返回的 start()。
func startTray(app *App) {
	if app == nil {
		return
	}
	trayOnce.Do(func() {
		// 托盘是附加能力：Linux 上没有 StatusNotifier 宿主、或遇到平台相关异常时，
		// 不能因此让整个应用起不来。
		defer func() {
			if r := recover(); r != nil {
				log.Printf("托盘图标启用失败（已忽略）：%v", r)
			}
		}()

		start, _ := systray.RunWithExternalLoop(func() { trayOnReady(app) }, func() {})

		// 创建状态栏条目必须在 UI 主线程：Wails 的 OnStartup 跑在 goroutine 里，
		// 所以这里交给按平台实现的调度（macOS 走 dispatch_async 到主队列）。
		runOnMainThread(start)
	})
}

// trayOnReady 在托盘初始化完成后装配图标与菜单。
// 它由 systray 在自己的 goroutine 里回调，所以自己也带一层 recover。
func trayOnReady(app *App) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("托盘图标装配失败（已忽略）：%v", r)
		}
	}()

	systray.SetIcon(trayIconFor(runtime.GOOS))
	systray.SetTooltip("LocalPass — 本地加密密码库")

	items := make(map[string]*systray.MenuItem, len(trayMenuItems))
	for i, spec := range trayMenuItems {
		if i == len(trayMenuItems)-1 {
			systray.AddSeparator()
		}
		items[spec.ID] = systray.AddMenuItem(spec.Title, spec.Tooltip)
	}

	go func() {
		for {
			select {
			case <-items["show"].ClickedCh:
				app.ShowWindow()
			case <-items["lock"].ClickedCh:
				// 与菜单栏「锁定密码库」同一个入口：锁库 + 重载界面，
				// 托盘随后仍可用「显示主窗口」把解锁页叫出来。
				app.LockAndReload()
			case <-items["quit"].ClickedCh:
				app.QuitApp()
				systray.Quit()
				return
			}
		}
	}()
}
