package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"localpass/core"
)

// davStub 是给 main 包同步流程用的小型 WebDAV 桩，支持认证、PUT/GET/HEAD/PROPFIND，
// 并可注入「GET 失败」等故障，验证同步不会在下载失败时反向覆盖云端。
type davStub struct {
	mu      sync.Mutex
	user    string
	pass    string
	file    []byte
	puts    int
	failGet bool
	failPut bool
	// dirs 目录集合：PUT 到不存在的父目录返回 404（与坚果云一致）
	dirs     map[string]bool
	readOnly bool // true 时 MKCOL/PUT 返回 403（无写权限）
	// conflictOnMissingParent 模拟坚果云：父目录不存在时文件请求返回 409（目录探测仍 404）
	conflictOnMissingParent bool
	srv                     *httptest.Server

	// 并发达成度：串行化同步后，同一时刻只应有一个请求在跑。
	active    int
	maxActive int
	// 慢网络模拟：非 nil 时对应请求会卡住，直到该 channel 被关闭。
	blockGet   chan struct{}
	blockPut   chan struct{}
	getEntered chan struct{}
	putEntered chan struct{}
}

// blockGets 让后续 GET 卡住；返回「释放函数」与「已进入 GET」的信号 channel。
func (d *davStub) blockGets() (release func(), entered <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	gate := make(chan struct{})
	sig := make(chan struct{}, 4)
	d.blockGet, d.getEntered = gate, sig
	return sync.OnceFunc(func() { close(gate) }), sig
}

// blockPuts 让后续 PUT 卡住（此时同步已经合并、落盘并取好了待上传快照）。
func (d *davStub) blockPuts() (release func(), entered <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	gate := make(chan struct{})
	sig := make(chan struct{}, 4)
	d.blockPut, d.putEntered = gate, sig
	return sync.OnceFunc(func() { close(gate) }), sig
}

func (d *davStub) maxConcurrent() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.maxActive
}

func (d *davStub) enter() {
	d.mu.Lock()
	d.active++
	if d.active > d.maxActive {
		d.maxActive = d.active
	}
	d.mu.Unlock()
}

func (d *davStub) leave() {
	d.mu.Lock()
	d.active--
	d.mu.Unlock()
}

func newDAVStub(user, pass string) *davStub {
	d := &davStub{user: user, pass: pass, dirs: map[string]bool{"/": true}}
	d.srv = httptest.NewServer(http.HandlerFunc(d.handle))
	return d
}

func (d *davStub) setReadOnly(v bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.readOnly = v
}

func (d *davStub) URL() string { return d.srv.URL + "/dav/" }
func (d *davStub) Close()      { d.srv.Close() }

func (d *davStub) content() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.file
}

func (d *davStub) putCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.puts
}

func (d *davStub) handle(w http.ResponseWriter, r *http.Request) {
	d.enter()
	defer d.leave()
	if u, p, ok := r.BasicAuth(); !ok || u != d.user || p != d.pass {
		w.Header().Set("WWW-Authenticate", `Basic realm="dav"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/dav")
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	if path == "" || path == "/" {
		if r.Method == "MKCOL" {
			w.WriteHeader(http.StatusForbidden) // 预置根目录，不允许重建
			return
		}
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	if d.conflictOnMissingParent && path != "/" {
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		d.mu.Lock()
		parentExists := d.dirs[parent]
		d.mu.Unlock()
		if !parentExists && r.Method != "MKCOL" {
			if r.Method == "PROPFIND" {
				w.WriteHeader(http.StatusNotFound)
			} else {
				w.WriteHeader(http.StatusConflict) // 坚果云：父目录缺失 → 409
			}
			return
		}
	}

	switch r.Method {
	case http.MethodHead:
		d.mu.Lock()
		data := d.file
		d.mu.Unlock()
		if data == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)

	case "PROPFIND":
		d.mu.Lock()
		data := d.file
		d.mu.Unlock()
		if data == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, fmt.Sprintf(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:propstat><D:prop><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified></D:prop></D:propstat></D:response></D:multistatus>`,
			len(data), time.Now().UTC().Format(http.TimeFormat)))

	case http.MethodGet:
		d.mu.Lock()
		gate, sig := d.blockGet, d.getEntered
		failGet := d.failGet
		d.mu.Unlock()
		if sig != nil {
			select {
			case sig <- struct{}{}:
			default:
			}
		}
		if gate != nil {
			<-gate
		}
		if failGet {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		d.mu.Lock()
		data := d.file
		d.mu.Unlock()
		if data == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write(data)

	case "MKCOL":
		d.mu.Lock()
		if d.readOnly {
			d.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		defer d.mu.Unlock()
		if d.dirs[path] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		if !d.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		d.dirs[path] = true
		w.WriteHeader(http.StatusCreated)

	case http.MethodPut:
		d.mu.Lock()
		ro := d.readOnly
		failPut := d.failPut
		d.mu.Unlock()
		if ro {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if failPut {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		d.mu.Lock()
		parent := path[:strings.LastIndex(path, "/")]
		if parent == "" {
			parent = "/"
		}
		hasParent := d.dirs[parent]
		d.mu.Unlock()
		if !hasParent {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// 卡在 PUT 时，本轮同步的「合并+落盘+取快照」已经完成，
		// 正好用来验证同步途中的写入不会被漏推。
		d.mu.Lock()
		gate, sig := d.blockPut, d.putEntered
		d.mu.Unlock()
		if sig != nil {
			select {
			case sig <- struct{}{}:
			default:
			}
		}
		if gate != nil {
			<-gate
		}
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.file = body
		d.puts++
		d.mu.Unlock()
		w.WriteHeader(http.StatusCreated)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// newUnlockedApp 造一个已解锁的 App（不启动本地 HTTP 服务，避免测试间抢 4848）。
// salt 决定派生密钥；多设备场景必须共用同一份盐，否则主密码相同也解不开对方的库
// （库文件头带盐，真实多端是靠复制/对齐库文件达成，见 docs/PROJECT.md 已知限制）。
func newUnlockedApp(t *testing.T, salt []byte) *App {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	app := NewApp()

	if salt == nil {
		generated, err := core.GenerateSalt()
		if err != nil {
			t.Fatalf("生成盐失败: %v", err)
		}
		salt = generated
	}
	key := core.DeriveKey("pw-test", salt)
	vault := core.NewEmptyVault()
	vk := &core.VaultKey{DEK: key, Salt: salt}
	if err := core.SaveVault(app.vaultPath, vk, vault); err != nil {
		t.Fatalf("写入密码库失败: %v", err)
	}
	app.applyUnlocked(vk, vault)
	t.Cleanup(func() { app.waitSyncIdle(30 * time.Second) })
	return app
}

// waitSyncIdle 等后台同步彻底结束（没有在跑的、也没有排队的）。
//
// 写入会通过 requestSync 起 goroutine 推云端；测试结束时它可能还在跑，
// 而 t.TempDir 的清理会与本地的原子写（.tmp + rename）撞车，报
// "TempDir RemoveAll cleanup: directory not empty"。收尾前先把同步排干净。
func (a *App) waitSyncIdle(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for {
		if a.syncPending.Load() == 0 && a.syncMu.TryLock() {
			a.syncMu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func addItem(t *testing.T, app *App, url, user, pass string) {
	t.Helper()
	if err := app.AddPassword(core.PasswordItem{
		Type: "password", Title: user, URL: url, Username: user, Password: pass,
	}); err != nil {
		t.Fatalf("新增条目失败: %v", err)
	}
}

// 首次配置坚果云：保存时就要把本机库推上去，界面不该再显示「云端没有文件」。
func TestUpdateSyncConfigPerformsFirstUpload(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")

	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(),
		"username": "nut@example.com",
		"password": "app-pass",
		"syncMode": "manual",
	}); err != nil {
		t.Fatalf("保存并连接失败: %v", err)
	}

	if len(stub.content()) == 0 {
		t.Fatal("首次保存配置后云端仍为空，说明没有完成首次上传")
	}
	if stub.putCount() != 1 {
		t.Errorf("应恰好上传一次，实际 %d", stub.putCount())
	}
}

// 服务器地址填了还不存在的子目录（/dav/LocalPass/）时，保存应自动建目录并完成首次上传，
// 而不是甩一个「上传失败（HTTP 404）」给用户。
func TestUpdateSyncConfigCreatesSubdirectory(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")

	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL() + "LocalPass/sub/",
		"username": "nut@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("应自动创建子目录后成功，实际: %v", err)
	}
	if stub.putCount() == 0 {
		t.Fatal("未发生上传")
	}

	// 再点一次立即同步应走正常流程
	if err := app.TriggerManualSync(); err != nil {
		t.Fatalf("同步失败: %v", err)
	}
}

// 凭据错误（坚果云用登录密码而非应用密码）必须当场报错，且不能留下坏配置。
func TestUpdateSyncConfigRejectsBadCredentials(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(),
		"username": "nut@example.com",
		"password": "login-password",
	})
	if err == nil {
		t.Fatal("错误密码应返回错误")
	}
	if !strings.Contains(err.Error(), "应用密码") {
		t.Errorf("错误信息应提示使用应用密码，实际: %v", err)
	}

	cfg := app.GetSyncConfig()
	if _, ok := cfg["webdav"]; ok {
		t.Error("验证失败后不应保留该 provider 配置")
	}
	if stub.putCount() != 0 {
		t.Error("认证失败时不应尝试上传")
	}
}

// 正常流程：第二次同步能拉到云端并推送合并结果。
func TestTriggerManualSyncRoundTrip(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	appA := newUnlockedApp(t, nil)
	addItem(t, appA, "https://a.example", "a-user", "pw-a")
	if err := appA.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}

	addItem(t, appA, "https://b.example", "b-user", "pw-b")
	if err := appA.TriggerManualSync(); err != nil {
		t.Fatalf("同步失败: %v", err)
	}

	before := stub.putCount()
	if before < 2 {
		t.Fatalf("同步后应再次上传，实际 PUT 次数 %d", before)
	}

	// 第二台设备：空库 + 同一主密码 + 同一份盐 + 同一云端
	appB := newUnlockedApp(t, appA.vaultKey.Salt)
	if err := appB.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("设备 B 配置失败: %v", err)
	}
	if err := appB.TriggerManualSync(); err != nil {
		t.Fatalf("设备 B 同步失败: %v", err)
	}

	items, err := appB.GetPasswords()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(items) < 2 {
		t.Fatalf("设备 B 应从云端合并到 2 条，实际 %d", len(items))
	}
}

// 下载失败时绝不能把本机库推上去覆盖云端（会丢数据），并且要把原因回传给界面。
func TestTriggerManualSyncDoesNotPushWhenDownloadFails(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://a.example", "a-user", "pw-a")
	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}
	baselinePuts := stub.putCount()

	stub.failGet = true
	err := app.TriggerManualSync()
	if err == nil {
		t.Fatal("下载失败时应返回错误，而不是静默成功")
	}
	if !strings.Contains(err.Error(), "下载失败") {
		t.Errorf("错误信息应包含下载失败原因，实际: %v", err)
	}
	if stub.putCount() != baselinePuts {
		t.Errorf("下载失败后不应推送（会覆盖云端），PUT 次数 %d → %d", baselinePuts, stub.putCount())
	}
}

// 用户实际踩到的场景：在坚果云根目录下自建子文件夹（如 /dav/我的坚果云/）。
// 旧实现会对预置根目录发 MKCOL，坚果云回 403，界面就报「云端认证失败（HTTP 403）」，
// 完全指向错误方向。现在应自动只建缺失的那一层并完成首次上传。
func TestUpdateSyncConfigToSubdirUnderPresetRoot(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")

	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL() + "我的坚果云/",
		"username": "nut@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("保存配置应成功（自动建子目录），实际: %v", err)
	}
	if stub.putCount() == 0 {
		t.Fatal("未完成首次上传")
	}
	if err := app.TriggerManualSync(); err != nil {
		t.Fatalf("再次同步应成功: %v", err)
	}
}

// 403 必须原样暴露成「被拒绝」，不能包装成认证失败 —— 否则用户会一直去改密码。
func TestUpdateSyncConfig403IsNotAuthError(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()
	stub.setReadOnly(true)

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")

	err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(),
		"username": "nut@example.com",
		"password": "app-pass",
	})
	if err == nil {
		t.Fatal("只读目录应失败")
	}
	if strings.Contains(err.Error(), "认证失败") {
		t.Fatalf("403 被误报为认证失败: %v", err)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("错误信息应带上状态码: %v", err)
	}
}

// 诊断报告要能让用户看懂卡在哪一步。
func TestDiagnoseSyncReport(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")
	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "nut@example.com", "password": "app-pass",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}

	report, err := app.DiagnoseSync("webdav")
	if err != nil {
		t.Fatalf("诊断失败: %v", err)
	}
	t.Logf("诊断报告：\n%s", report)
	if !strings.Contains(report, "PROPFIND") || !strings.Contains(report, "HEAD") {
		t.Fatalf("报告缺少探测步骤:\n%s", report)
	}
	if !strings.Contains(report, stub.URL()) {
		t.Fatalf("报告应包含实际请求地址:\n%s", report)
	}
	if !strings.Contains(report, "HTTP 200") && !strings.Contains(report, "HTTP 207") {
		t.Fatalf("报告应包含状态码:\n%s", report)
	}
}

// 用户实测场景：坚果云对 /dav/LocalPass/data.vault 的 HEAD 返回 409，
// PROPFIND /dav/LocalPass/ 返回 404。保存配置时必须走「建目录 → 首次上传」，
// 而不是把 409 当成硬失败回滚。
func TestUpdateSyncConfigCreatesMissingDirOn409(t *testing.T) {
	stub := newDAVStub("nut@example.com", "app-pass")
	defer stub.Close()
	stub.conflictOnMissingParent = true

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://example.com", "alice", "pw1")

	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL() + "LocalPass/",
		"username": "nut@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("保存应自动创建目录并完成首次上传，实际: %v", err)
	}
	if stub.putCount() == 0 {
		t.Fatal("未发生上传")
	}
	if err := app.TriggerManualSync(); err != nil {
		t.Fatalf("再次同步应成功: %v", err)
	}
}

// cloudItemCount 解密云端当前密文并数可见条目；解不开或为空返回 -1。
func cloudItemCount(stub *davStub, app *App) int {
	blob := stub.content()
	if len(blob) == 0 {
		return -1
	}
	app.mu.RLock()
	dek := append([]byte(nil), app.activeKey...)
	app.mu.RUnlock()
	v, err := core.LoadVaultFromData(blob, dek)
	if err != nil {
		return -1
	}
	return len(v.VisibleItems())
}

// 并发点「立即同步」时，同一时刻只能有一轮在打云端。
// 以前每次落盘都起一个独立 goroutine：请求量成倍放大（坚果云会 403），
// 且多个 goroutine 的推送顺序不确定，云端可能短暂退回旧快照。
func TestSyncIsSerialized(t *testing.T) {
	stub := newDAVStub("u", "p")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://serial.example", "alice", "pw")
	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "u", "password": "p", "syncMode": "manual",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = app.TriggerManualSync()
		}()
	}
	wg.Wait()

	if got := stub.maxConcurrent(); got > 1 {
		t.Fatalf("同步未串行化：同一时刻有 %d 个云端请求在跑", got)
	}
}

// 下载途中被锁定、并换成了另一份库：这一轮同步必须作废，
// 绝不能把旧库的合并结果写进新会话的库。
func TestSyncAbortsWhenSessionChanged(t *testing.T) {
	stub := newDAVStub("u", "p")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	addItem(t, app, "https://old.example", "old", "pw")
	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "u", "password": "p", "syncMode": "manual",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}

	release, entered := stub.blockGets()

	errCh := make(chan error, 1)
	go func() { errCh <- app.TriggerManualSync() }()
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("同步没有发起下载")
	}

	// 模拟：同步卡在下载时用户锁定，并用另一份库解锁
	app.LockInPlace()
	otherSalt, _ := core.GenerateSalt()
	otherKey := core.DeriveKey("other-pw", otherSalt)
	app.applyUnlocked(&core.VaultKey{DEK: otherKey, Salt: otherSalt}, core.NewEmptyVault())
	release()

	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "已取消") {
			t.Fatalf("应报告同步已取消，实际: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("同步没有返回")
	}

	items, err := app.GetPasswords()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("新库不应被旧会话的数据污染，实际 %d 条", len(items))
	}
}

// 同步已经合并完、正在上传时又写入的新条目，必须由下一轮补推上去。
// 这是 requestSync 的「pending 补跑」路径：只排队不并发。
func TestWriteDuringUploadIsPushed(t *testing.T) {
	stub := newDAVStub("u", "p")
	defer stub.Close()

	app := newUnlockedApp(t, nil)
	if err := app.UpdateSyncConfig("webdav", map[string]string{
		"endpoint": stub.URL(), "username": "u", "password": "p",
	}); err != nil {
		t.Fatalf("配置失败: %v", err)
	}

	release, entered := stub.blockPuts()

	// auto 模式下写入会触发同步；这条写入的同步会卡在 PUT
	addItem(t, app, "https://first.example", "alice", "pw1")
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("同步没有走到上传阶段")
	}

	// 此刻本轮快照已定，再写一条：只能排队等下一轮
	addItem(t, app, "https://second.example", "bob", "pw2")
	release()

	deadline := time.Now().Add(20 * time.Second)
	for cloudItemCount(stub, app) != 2 {
		if time.Now().After(deadline) {
			t.Fatalf("同步途中的写入没有被补推，云端只有 %d 条", cloudItemCount(stub, app))
		}
		time.Sleep(20 * time.Millisecond)
	}
}
