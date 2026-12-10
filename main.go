package main

import (
	"embed"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

const appVersion = "2.1.17"

// cliArgs 是自实现的命令行解析结果。
//
// 不用 flag 包有两个原因：macOS 从 Finder 启动会带 `-psn_0_123456` 这类参数，
// flag 会直接报错退出；另外 --sync-every=15m 这类「同名开关多种形态」需要容错。
type cliArgs struct {
	Service       bool
	Background    bool
	Status        bool
	Stop          bool
	Help          bool
	Version       bool
	Addr          string
	UseKeyring    bool
	AskPassword   bool
	PasswordStdin bool
	Remember      bool
	LogFile       string
	SyncEvery     time.Duration
	IdleLock      time.Duration
}

func defaultCLIArgs() cliArgs {
	return cliArgs{
		UseKeyring: true,
		SyncEvery:  15 * time.Minute,
	}
}

// parseCLI 容错解析参数：未知参数静默忽略（Finder/系统注入的都不影响启动）。
func parseCLI(argv []string) cliArgs {
	a := defaultCLIArgs()
	for i := 0; i < len(argv); i++ {
		raw := argv[i]
		if raw == "" {
			continue
		}
		name, value, hasValue := strings.Cut(raw, "=")
		name = strings.TrimLeft(name, "-")
		if name == "" || strings.HasPrefix(name, "psn_") {
			continue
		}

		next := func() (string, bool) {
			if hasValue {
				return value, true
			}
			if i+1 < len(argv) {
				i++
				return argv[i], true
			}
			return "", false
		}

		switch strings.ToLower(name) {
		case "s", "service", "daemon":
			a.Service = true
		case "background", "bg", "minimised", "minimized":
			a.Background = true
		case "status":
			a.Status = true
		case "stop":
			a.Stop = true
		case "h", "help":
			a.Help = true
		case "v", "version":
			a.Version = true
		case "addr", "listen":
			if v, ok := next(); ok {
				a.Addr = v
			}
		case "log", "log-file":
			if v, ok := next(); ok {
				a.LogFile = v
			}
		case "keyring":
			a.UseKeyring = true
		case "no-keyring":
			a.UseKeyring = false
		case "ask-password", "ask":
			a.AskPassword = true
		case "password-stdin":
			a.PasswordStdin = true
		case "remember":
			a.Remember = true
		case "sync-every":
			if v, ok := next(); ok {
				a.SyncEvery = parseDuration(v)
			}
		case "idle-lock":
			if v, ok := next(); ok {
				a.IdleLock = parseDuration(v)
			}
		}
	}
	return a
}

// parseDuration 支持 "15m" / "900"（秒）/ "0"（关闭）。
func parseDuration(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `LocalPass %s — 本地密码库

用法：
  LocalPass                    以图形界面启动
  LocalPass --background       以最小化窗口启动（后台驻留）

「服务模式」（无窗口、只跑本地接口）平时在「设置 → 后台服务」里一键切换，
下面的命令只用于脚本、开机自启或排障：

服务模式参数：
  --service, -s                后台服务模式，只提供浏览器扩展用的本地 API
  --addr 127.0.0.1:4848        监听地址（扩展固定访问 4848，改端口需同步改扩展）
  --keyring / --no-keyring     是否优先用系统钥匙串解锁（默认 --keyring）
  --ask-password               强制交互输入主密码（不回显）
  --password-stdin             从标准输入读取主密码，适合脚本/LaunchAgent
  --remember                   解锁后把密钥写入系统钥匙串，下次免密启动
  --sync-every 15m             周期同步间隔，0 关闭（默认 15m）
  --idle-lock 30m              空闲多久清空内存密钥，0 不清空（默认 0）
  --log <path>                 日志文件，"-" 输出到标准错误

管理命令：
  --status                     查看后台服务状态
  --stop                       停止后台服务
  --version / --help

示例：
  LocalPass --service --ask-password --remember
  echo "$PW" | LocalPass --service --password-stdin
  LocalPass --status
`, appVersion)
}

func main() {
	args := parseCLI(os.Args[1:])

	switch {
	case args.Help:
		printUsage(os.Stdout)
		return
	case args.Version:
		fmt.Printf("LocalPass %s (%s/%s)\n", appVersion, runtime.GOOS, runtime.GOARCH)
		return
	case args.Status:
		os.Exit(runServiceStatus())
	case args.Stop:
		os.Exit(runServiceStop())
	case args.Service:
		os.Exit(runService(serviceOptions{
			Addr:          args.Addr,
			UseKeyring:    args.UseKeyring,
			AskPassword:   args.AskPassword,
			PasswordStdin: args.PasswordStdin,
			Remember:      args.Remember,
			LogFile:       args.LogFile,
			SyncEvery:     args.SyncEvery,
			IdleLock:      args.IdleLock,
		}))
	}

	runGUI(args)
}

func runGUI(args cliArgs) {
	app := NewApp()

	appOptions := &options.App{
		Title:     "localpass",
		Width:     1024,
		Height:    768,
		MinWidth:  880,
		MinHeight: 600,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		OnStartup:        app.startup,
		// 后台驻留：关窗时最小化而不是退出（见 App.beforeClose）
		OnBeforeClose: app.beforeClose,
		// 再次启动时把已有窗口叫回前台，避免「进程在跑却看不到窗口」
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "cn.localpass.app",
			OnSecondInstanceLaunch: func(data options.SecondInstanceData) {
				app.ShowWindow()
			},
		},
		Bind: []interface{}{
			app,
		},
	}

	if runtime.GOOS == "darwin" {
		// 去掉原生标题栏（那一条只有窗口名的空带），内容直接顶到窗口上沿，
		// 只把红绿灯按钮内浮在左上角 —— 与 VS Code / Safari 的观感一致。
		// Windows/Linux 保留系统边框：那边没有「只隐藏标题、保留按钮」的等价能力，
		// 强行 Frameless 会让窗口既拖不动也关不掉。
		appOptions.Mac = &mac.Options{
			TitleBar: mac.TitleBarHiddenInset(),
		}
	}

	if args.Background {
		// 最小化启动：窗口在 Dock/任务栏里，点击即可展开；托盘图标一样可用
		appOptions.WindowStartState = options.Minimised
	}

	if runtime.GOOS == "darwin" {
		appOptions.Menu = buildMenu(app)
	}

	if err := wails.Run(appOptions); err != nil {
		println("Error:", err.Error())
		os.Exit(1)
	}
}

// buildMenu 自定义应用菜单，唯一目的是让「退出」走 App.QuitApp：
// Wails 的默认退出项直接调 terminate:，会先命中 OnBeforeClose，被我们的
// 「关窗驻留」逻辑拦下来 —— 自定义菜单项就能先把 quitting 标记置上。
func buildMenu(app *App) *menu.Menu {
	m := menu.NewMenu()
	appMenu := m.AddSubmenu("LocalPass")
	appMenu.AddText("显示主窗口", nil, func(*menu.CallbackData) { app.ShowWindow() })
	appMenu.AddText("驻留后台", keys.CmdOrCtrl("w"), func(*menu.CallbackData) { app.HideToBackground() })
	appMenu.AddText("锁定密码库", keys.CmdOrCtrl("l"), func(*menu.CallbackData) {
		app.LockAndReload()
	})
	appMenu.AddSeparator()
	appMenu.AddText("退出 LocalPass", keys.CmdOrCtrl("q"), func(*menu.CallbackData) { app.QuitApp() })

	m.Append(menu.EditMenu())
	m.Append(menu.WindowMenu())
	return m
}
