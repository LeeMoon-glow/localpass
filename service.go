package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"localpass/internal/svcproc"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"localpass/core"

	"github.com/zalando/go-keyring"
	"golang.org/x/term"
)

// 服务模式（--service）：不创建窗口、不加载 WebView，只跑本地 HTTP 服务
// 和可选的周期同步。进程常驻内存十几 MB，浏览器扩展照常工作。
//
//	LocalPass --service                 # 优先用系统钥匙串里的密钥解锁
//	LocalPass --service --ask-password  # 交互输入主密码（会写入钥匙串）
//	echo "pw" | LocalPass --service --password-stdin
//	LocalPass --status / --stop         # 查看 / 停止后台服务

const (
	servicePidName = "service.pid"
	serviceLogName = "service.log"
	// logSoftLimit 日志超过该尺寸时轮转一次（service.log → service.log.1）
	logSoftLimit = 2 << 20
)

type serviceState struct {
	PID       int    `json:"pid"`
	Addr      string `json:"addr"`
	StartedAt int64  `json:"startedAt"`
	Unlocked  bool   `json:"unlocked"`
}

type serviceOptions struct {
	Addr          string        // 监听地址，空 = 配置文件/默认 127.0.0.1:4848
	UseKeyring    bool          // 优先从系统钥匙串取密钥
	AskPassword   bool          // 强制交互输入主密码
	PasswordStdin bool          // 从标准输入读取主密码（管道/自动化）
	Remember      bool          // 成功解锁后把密钥写入钥匙串
	LogFile       string        // 日志文件路径，空 = 默认 ~/.localpass/service.log
	SyncEvery     time.Duration // 周期同步间隔，0 = 关闭
	IdleLock      time.Duration // 空闲多久清空内存密钥，0 = 不清空
}

// ---- pid / 状态文件 ----

func serviceStatePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".localpass")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, servicePidName), nil
}

// readServiceState 读取并校验后台服务状态；进程已不存在时视为未运行。
func readServiceState() (pid int, addr string, ok bool) {
	p, err := serviceStatePath()
	if err != nil {
		return 0, "", false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return 0, "", false
	}
	var st serviceState
	if err := json.Unmarshal(raw, &st); err != nil || st.PID <= 0 {
		return 0, "", false
	}
	if st.PID == os.Getpid() {
		return 0, "", false
	}
	if !svcproc.Alive(st.PID) {
		return 0, "", false
	}
	return st.PID, st.Addr, true
}

func writeServiceState(pid int, addr string) error {
	p, err := serviceStatePath()
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(serviceState{
		PID:       pid,
		Addr:      addr,
		StartedAt: time.Now().UnixMilli(),
		Unlocked:  true,
	}, "", "  ")
	return os.WriteFile(p, raw, 0o600)
}

func removeServiceState() {
	if p, err := serviceStatePath(); err == nil {
		_ = os.Remove(p)
	}
}

// ---- 日志 ----

// newServiceLogger 返回日志器与关闭函数。logPath 为空时写默认文件。
func newServiceLogger(logPath string) (*log.Logger, func()) {
	if logPath == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			logPath = filepath.Join(home, ".localpass", serviceLogName)
		}
	}
	if logPath == "-" || logPath == "" {
		return log.New(os.Stderr, "", log.LstdFlags), func() {}
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
	// 简单轮转：超过上限就把旧日志留一份，避免常驻把磁盘写满
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > logSoftLimit {
		_ = os.Rename(logPath, logPath+".1")
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return log.New(os.Stderr, "", log.LstdFlags), func() {}
	}
	return log.New(f, "", log.LstdFlags), func() { _ = f.Close() }
}

// ---- 解锁 ----

func keyFromKeyring() ([]byte, bool) {
	keyHex, err := keyring.Get(keyringService, keyringUser)
	if err != nil || keyHex == "" {
		return nil, false
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) == 0 {
		return nil, false
	}
	return key, true
}

// readMasterPassword 依次尝试：显式 --ask-password 交互 / 环境变量 / stdin。
func readMasterPassword(opts serviceOptions) (string, error) {
	if v := strings.TrimSpace(os.Getenv("LOCALPASS_PASSWORD")); v != "" && !opts.AskPassword {
		return v, nil
	}

	if opts.PasswordStdin {
		r := bufio.NewReader(os.Stdin)
		line, err := r.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("读取标准输入失败: %w", err)
		}
		pw := strings.TrimRight(line, "\r\n")
		if pw == "" {
			return "", errors.New("标准输入为空，未提供主密码")
		}
		return pw, nil
	}

	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "主密码: ")
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("读取主密码失败: %w", err)
		}
		pw := strings.TrimSpace(string(raw))
		if pw == "" {
			return "", errors.New("未输入主密码")
		}
		return pw, nil
	}

	return "", errors.New("无法获取主密码：请用 --password-stdin 传入，或先运行 GUI 解锁一次（密钥会存入系统钥匙串），或设置 LOCALPASS_PASSWORD")
}

// unlockForService 用钥匙串或主密码解锁，并把状态装进 App。
func unlockForService(app *App, opts serviceOptions, logf func(string, ...any)) error {
	blob, err := os.ReadFile(app.vaultPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("密码库不存在（%s），请先启动 GUI 创建密码库", app.vaultPath)
		}
		return fmt.Errorf("读取密码库失败: %w", err)
	}
	if opts.UseKeyring {
		if key, ok := keyFromKeyring(); ok {
			// 钥匙串里存的是 DEK，读明文头即可构造 VaultKey
			if vk, kerr := core.KeyFromBlob(blob, key); kerr == nil {
				if v, lerr := core.VaultFromKey(vk, blob); lerr == nil {
					app.applyUnlocked(vk, v)
					logf("已使用系统钥匙串解锁密码库")
					return nil
				}
			}
			logf("钥匙串中的密钥无法解密当前密码库，改用主密码")
		} else {
			logf("未在钥匙串中找到密钥，改用主密码")
		}
	}

	pw, err := readMasterPassword(opts)
	if err != nil {
		return err
	}
	vk, vault, err := app.openVaultWithPassword(blob, pw)
	if err != nil {
		return errors.New("主密码错误或密码库已损坏")
	}
	app.applyUnlocked(vk, vault)
	logf("已使用主密码解锁密码库")

	if opts.Remember {
		_ = keyring.Set(keyringService, keyringUser, hex.EncodeToString(vk.DEK))
		logf("密钥已写入系统钥匙串，下次可直接 --service 免密启动")
	}
	return nil
}

// ---- 运行 ----

// runService 启动后台服务并阻塞到收到退出信号，返回进程退出码。
func runService(opts serviceOptions) int {
	logger, closeLog := newServiceLogger(opts.LogFile)
	defer closeLog()
	logf := func(format string, args ...any) { logger.Printf(format, args...) }

	if pid, addr, ok := readServiceState(); ok {
		logf("已有后台服务在运行 (pid=%d, %s)，本次启动忽略", pid, addr)
		fmt.Printf("LocalPass 后台服务已在运行: pid=%d 监听=%s\n", pid, addr)
		return 0
	}

	app := NewApp()
	if opts.Addr != "" {
		app.setListenAddr(opts.Addr)
		if opts.Addr != core.DefaultAddr {
			logf("注意：监听地址已改为 %s，浏览器扩展固定访问 %s，自动填充需要同步修改扩展", opts.Addr, core.DefaultAddr)
		}
	}
	app.server.Logf = logf

	if err := unlockForService(app, opts, logf); err != nil {
		logf("启动失败: %v", err)
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		return 1
	}

	// 服务模式没有窗口，启动即常驻；重复 Start 也会返回 nil（幂等）
	app.startLocalServer()
	stats := app.server.Stats()
	if !stats.Running {
		logf("本地服务未能启动")
		fmt.Fprintln(os.Stderr, "本地服务未能启动（端口可能被其它进程占用）")
		return 1
	}

	if err := writeServiceState(os.Getpid(), stats.Addr); err != nil {
		logf("写入状态文件失败: %v", err)
	}
	logf("服务模式已启动: http://%s (pid=%d)", stats.Addr, os.Getpid())
	fmt.Printf("LocalPass 服务模式已启动: http://%s (pid=%d)\n", stats.Addr, os.Getpid())
	fmt.Println("使用 LocalPass --status 查看状态，LocalPass --stop 停止服务")

	// Argon2id 派生期间会占用约 64MB 临时内存，解锁完成后立刻还给系统
	debug.FreeOSMemory()

	// 周期同步：仅在配置了 provider 时才真正联网
	if opts.SyncEvery > 0 {
		go func() {
			t := time.NewTicker(opts.SyncEvery)
			defer t.Stop()
			for range t.C {
				if !app.IsUnlocked() {
					continue
				}
				if len(app.syncMgr.GetProviders()) == 0 {
					continue
				}
				if err := app.TriggerManualSync(); err != nil {
					logf("[sync] 周期同步失败: %v", err)
				} else {
					logf("[sync] 周期同步完成")
				}
			}
		}()
		logf("周期同步已开启：每 %s", opts.SyncEvery)
	}

	// 空闲清空密钥：安全性换可用性，默认关闭
	if opts.IdleLock > 0 {
		go func() {
			// 检查间隔跟随阈值缩放，避免「设了 5s 却要等 30s」
			interval := opts.IdleLock / 3
			if interval < 2*time.Second {
				interval = 2 * time.Second
			}
			if interval > 30*time.Second {
				interval = 30 * time.Second
			}
			t := time.NewTicker(interval)
			defer t.Stop()
			for range t.C {
				if !app.IsUnlocked() {
					continue
				}
				if app.server.IdleSeconds() >= int64(opts.IdleLock.Seconds()) {
					logf("空闲超过 %s，已清空内存中的密钥（扩展请求将返回 401）", opts.IdleLock)
					app.LockInPlace()
				}
			}
		}()
	}

	// 空闲时归还堆内存，抑制常驻进程 RSS 缓慢增长
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for range t.C {
			if app.server.IdleSeconds() >= 120 {
				debug.FreeOSMemory()
			}
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	sig := <-sigCh
	logf("收到信号 %s，正在退出", sig)
	app.server.Stop()
	app.LockInPlace()
	removeServiceState()
	fmt.Println("LocalPass 后台服务已停止")
	return 0
}

// ---- status / stop ----

func probeService(addr string) (map[string]any, error) {
	if addr == "" {
		addr = core.DefaultAddr
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/status")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("服务返回 HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// runServiceStatus 打印后台服务状态，未运行时返回退出码 1。
func runServiceStatus() int {
	pid, addr, ok := readServiceState()
	if !ok {
		fmt.Println("后台服务未运行")
		return 1
	}
	fmt.Printf("后台服务运行中  pid=%d  监听=%s\n", pid, addr)
	info, err := probeService(addr)
	if err != nil {
		fmt.Printf("健康检查：无响应（%v）\n", err)
		return 1
	}
	unlocked := false
	if v, ok := info["unlocked"].(bool); ok {
		unlocked = v
	}
	state := "已锁定"
	if unlocked {
		state = "已解锁"
	}
	uptime := int64(0)
	if v, ok := info["uptimeSeconds"].(float64); ok {
		uptime = int64(v)
	}
	requests := int64(0)
	if v, ok := info["requests"].(float64); ok {
		requests = int64(v)
	}
	fmt.Printf("健康检查：正常  状态=%s  已运行=%s  累计请求=%d\n", state, humanDuration(time.Duration(uptime)*time.Second), requests)
	return 0
}

// runServiceStop 停止后台服务，返回退出码。
func runServiceStop() int {
	pid, _, ok := readServiceState()
	if !ok {
		fmt.Println("后台服务未运行")
		return 0
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		removeServiceState()
		fmt.Println("后台服务已不在运行")
		return 0
	}
	if err := svcproc.Terminate(proc); err != nil {
		fmt.Printf("停止失败（pid=%d）：%v\n", pid, err)
		return 1
	}
	// 等进程真正退出，避免用户紧接着重启时撞上端口占用
	for i := 0; i < 50; i++ {
		if !svcproc.Alive(pid) {
			removeServiceState()
			fmt.Printf("后台服务已停止 (pid=%d)\n", pid)
			return 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Printf("已发送停止信号，进程 %d 仍在退出中\n", pid)
	return 0
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
}
