// 服务模式：CLI 解析、状态文件、模式切换与本地 API 准入。

//go:build !windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"localpass/core"
	"localpass/internal/svcproc"
)

// ---- 来自 service_test.go ----
func TestParseCLI(t *testing.T) {
	a := parseCLI([]string{"-psn_0_123456", "--service", "--no-keyring", "--addr", "127.0.0.1:9999",
		"--sync-every=30m", "--idle-lock", "600", "--log=-"})
	if !a.Service {
		t.Error("--service 未识别")
	}
	if a.UseKeyring {
		t.Error("--no-keyring 未生效")
	}
	if a.Addr != "127.0.0.1:9999" {
		t.Errorf("--addr 解析错误: %q", a.Addr)
	}
	if a.SyncEvery != 30*time.Minute {
		t.Errorf("--sync-every 解析错误: %v", a.SyncEvery)
	}
	if a.IdleLock != 600*time.Second {
		t.Errorf("--idle-lock 纯数字应按秒解析: %v", a.IdleLock)
	}
	if a.LogFile != "-" {
		t.Errorf("--log 解析错误: %q", a.LogFile)
	}
}

func TestParseCLIDefaultsAreGUI(t *testing.T) {
	a := parseCLI(nil)
	if a.Service || a.Status || a.Stop {
		t.Error("无参数时应启动 GUI")
	}
	if !a.UseKeyring {
		t.Error("钥匙串解锁应默认开启")
	}
	if a.SyncEvery != 15*time.Minute {
		t.Errorf("默认同步间隔应为 15m，实际 %v", a.SyncEvery)
	}
}

func TestServiceStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	if _, _, ok := readServiceState(); ok {
		t.Fatal("空目录不应报告服务在运行")
	}
	if err := writeServiceState(os.Getpid(), "127.0.0.1:4848"); err != nil {
		t.Fatalf("写状态文件失败: %v", err)
	}
	// 当前进程等于 pid 文件中记录的 pid 时视为「不是常驻服务」，避免自己探测自己
	if _, _, ok := readServiceState(); ok {
		t.Error("当前进程自身不应被认作后台服务")
	}
	removeServiceState()
	if _, err := os.Stat(filepath.Join(dir, ".localpass", servicePidName)); !os.IsNotExist(err) {
		t.Error("状态文件未被清理")
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[int64]string{
		0:    "0 秒",
		59:   "59 秒",
		90:   "1 分 30 秒",
		3700: "1 小时 1 分",
	}
	for sec, want := range cases {
		if got := humanDuration(time.Duration(sec) * time.Second); got != want {
			t.Errorf("humanDuration(%d) = %q, want %q", sec, got, want)
		}
	}
}

// 自启开关的读写闭环：startNow=false 只落文件，不会真的拉起进程。

// ---- 来自 service_switch_test.go ----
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
	if svcproc.Alive(proc.Pid) {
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

// ---- 来自 local_api_test.go ----
// 本地接口的端到端验证（真起 HTTP 服务，不走 handler 直调）：
// 没 domain 一律 400（不能整库拉走），带 domain 只返回同站条目。
func TestLocalAPIPasswordsRequiresDomain(t *testing.T) {
	app := newUnlockedApp(t, nil)
	if err := app.AddPassword(core.PasswordItem{
		Type: "password", Title: "ex", URL: "https://example.com", Username: "alice", Password: "pw",
	}); err != nil {
		t.Fatalf("新增条目失败: %v", err)
	}
	if err := app.server.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("启动本地服务失败: %v", err)
	}
	defer app.server.Stop()

	base := "http://" + app.server.Addr() + "/api/passwords"
	client := &http.Client{Timeout: 3 * time.Second}

	var callSeq byte
	// 数据接口现在只有密文可用：明文请求会被 426 挡住，所以测试也要走加密通道
	ch, err := core.NewChannel(app.extensionToken())
	if err != nil {
		t.Fatalf("构造加密通道失败: %v", err)
	}

	get := func(url string, headers map[string]string) (int, []core.PasswordItem) {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatalf("构造请求失败: %v", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		// 只有带令牌的请求才需要加密头；其余测量的是准入拒绝，先让它被 401/403 拦住
		var reqNonce []byte
		if _, ok := headers["X-LocalPass-Token"]; ok {
			// 每个请求换一个 nonce：服务端有防重放，重复用会被 400
			callSeq++
			reqNonce = make([]byte, 12)
			copy(reqNonce, []byte("nonce-000000"))
			reqNonce[11] = byte(callSeq)
			req.Header.Set("X-LP-Enc", "v1")
			req.Header.Set("X-LP-Nonce", base64.RawURLEncoding.EncodeToString(reqNonce))
			req.Header.Set("X-LP-Ts", strconv.FormatInt(time.Now().Unix(), 10))
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("请求失败 %s: %v", url, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.Header.Get("X-LP-Enc") != "" && len(body) > 0 {
			sealed, derr := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(body)))
			if derr == nil {
				resNonce, _ := base64.RawURLEncoding.DecodeString(resp.Header.Get("X-LP-Nonce"))
				if plain, oerr := ch.OpenResponse(reqNonce, resNonce, sealed); oerr == nil {
					body = plain
				}
			}
		}
		var items []core.PasswordItem
		_ = json.Unmarshal(body, &items)
		return resp.StatusCode, items
	}

	tok := app.extensionToken()
	if tok == "" {
		t.Fatal("应自动生成扩展访问令牌")
	}
	ext := map[string]string{"X-LocalPass-Token": tok, "Origin": "chrome-extension://localtest"}

	// 安全边界：没有令牌、或来源是网页，都不许读数据
	if code, _ := get(base+"?domain=example.com", nil); code != http.StatusUnauthorized {
		t.Fatalf("缺令牌应 401，实际 %d", code)
	}
	if code, _ := get(base+"?domain=example.com", map[string]string{"X-LocalPass-Token": tok, "Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Fatalf("网页来源应 403，实际 %d", code)
	}

	if code, _ := get(base, ext); code != http.StatusBadRequest {
		t.Fatalf("不带 domain 应返回 400，实际 %d", code)
	}
	if code, items := get(base+"?domain=example.com", ext); code != 200 || len(items) != 1 {
		t.Fatalf("同站查询应返回 1 条，实际 %d / %d 条", code, len(items))
	}
	if code, items := get(base+"?domain=evil-example.com", ext); code != 200 || len(items) != 0 {
		t.Fatalf("相似域名不应命中条目，实际 %d / %d 条", code, len(items))
	}
	// 公共后缀不能当查询条件
	if code, items := get(base+"?domain=com", ext); code != 200 || len(items) != 0 {
		t.Fatalf("?domain=com 不应返回条目，实际 %d / %d 条", code, len(items))
	}
}
