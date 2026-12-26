package core

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func newTestProvider(t *testing.T, f *fakeWebDAV) *ProviderWebDAV {
	t.Helper()
	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL(),
		"username": "user@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}
	return p
}

// 首次配置：云端没有文件时，GetFileInfo 必须返回「文件不存在」这个可判别错误，
// 而不是笼统的失败 —— UI 要靠它区分「还没上传」和「配置失效」。
func TestWebDAVFileInfoMissing(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()
	p := newTestProvider(t, f)

	_, err := p.GetFileInfo()
	if err == nil {
		t.Fatal("空云端应返回错误")
	}
	if !errors.Is(err, ErrRemoteFileNotFound) {
		t.Fatalf("应为 ErrRemoteFileNotFound，实际: %v", err)
	}
}

func TestWebDAVUploadThenInfo(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()
	p := newTestProvider(t, f)

	payload := []byte("encrypted-vault-bytes")
	if err := p.UploadVault(payload); err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if got := f.get("/data.vault"); string(got) != string(payload) {
		t.Fatalf("云端内容不符: %q", got)
	}

	info, err := p.GetFileInfo()
	if err != nil {
		t.Fatalf("上传后应能读到文件信息: %v", err)
	}
	if info.Size != int64(len(payload)) {
		t.Errorf("大小应为 %d，实际 %d", len(payload), info.Size)
	}
	if info.LastModified == "" {
		t.Error("应返回最后更新时间")
	}

	got, err := p.DownloadVault()
	if err != nil || string(got) != string(payload) {
		t.Fatalf("下载内容不符: %v %q", err, got)
	}
}

// 有些 WebDAV 实现不支持 HEAD（返回 405），此时必须回退到 PROPFIND，
// 否则 UI 会一直显示「0.00 KB / 未能读取」。
func TestWebDAVFileInfoFallsBackToPropfind(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()
	f.disableH = true
	p := newTestProvider(t, f)

	if err := p.UploadVault([]byte("abc12345")); err != nil {
		t.Fatalf("上传失败: %v", err)
	}

	info, err := p.GetFileInfo()
	if err != nil {
		t.Fatalf("HEAD 不被支持时应回退 PROPFIND，实际报错: %v", err)
	}
	if info.Size != 8 {
		t.Errorf("PROPFIND 解析出的应为 8 字节，实际 %d", info.Size)
	}
}

// 密码错误（例如坚果云用了登录密码而非应用密码）必须报「认证失败」，不能当成文件不存在。
func TestWebDAVAuthFailureIsExplicit(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL(),
		"username": "user@example.com",
		"password": "login-password", // 错的：坚果云需要应用密码
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}

	if _, err := p.GetFileInfo(); err == nil || errors.Is(err, ErrRemoteFileNotFound) {
		t.Fatalf("应报认证失败，实际: %v", err)
	} else if !errors.Is(err, ErrRemoteAuth) {
		t.Fatalf("应为 ErrRemoteAuth，实际: %v", err)
	}

	if err := p.UploadVault([]byte("x")); err == nil || !errors.Is(err, ErrRemoteAuth) {
		t.Fatalf("上传也应报认证失败，实际: %v", err)
	}

	if _, err := p.GetUserInfo(); err == nil {
		t.Fatal("凭据错误时 GetUserInfo 不应声称已连接")
	}
}

// endpoint 容错：缺协议头、多余斜杠都要能拼出正确 URL。
func TestWebDAVEndpointNormalize(t *testing.T) {
	// 坚果云根地址会被补上 LocalPass/ 子目录（根目录不可写，见 readOnlyRootHosts）
	want := "https://dav.jianguoyun.com/dav/LocalPass/"
	cases := map[string]string{
		"https://dav.jianguoyun.com/dav":      want,
		"https://dav.jianguoyun.com/dav/":     want,
		"dav.jianguoyun.com/dav":              want,
		"  https://dav.jianguoyun.com/dav/  ": want,
		"https://dav.jianguoyun.com":          want,
		"dav.jianguoyun.com":                  want,
	}
	for in, want := range cases {
		p := &ProviderWebDAV{}
		if err := p.Authorize(map[string]string{"endpoint": in, "username": "u", "password": "p"}); err != nil {
			t.Fatalf("%q Authorize 失败: %v", in, err)
		}
		if p.endpoint != want {
			t.Errorf("%q → %q，期望 %q", in, p.endpoint, want)
		}
	}
}

// 404 的真实来源：目标目录不存在。PUT 之前要能把多级目录建出来，
// 否则用户填了 /dav/LocalPass/ 这类子目录就会一直「上传失败（HTTP 404）」。
func TestWebDAVUploadCreatesMissingCollection(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL() + "LocalPass/sub/",
		"username": "user@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}

	if err := p.UploadVault([]byte("payload")); err != nil {
		t.Fatalf("应自动创建目录后上传成功，实际: %v", err)
	}
	if got := f.get("/LocalPass/sub/data.vault"); string(got) != "payload" {
		t.Fatalf("文件未写到预期路径: %q", got)
	}
}

// 已经存在的目录不能因为 MKCOL 返回 405 而判定失败。
func TestWebDAVUploadToExistingCollection(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := newTestProvider(t, f) // endpoint = /dav/
	for i := 0; i < 2; i++ {
		if err := p.UploadVault([]byte("v")); err != nil {
			t.Fatalf("第 %d 次上传失败: %v", i+1, err)
		}
	}
	if f.putCount() == 0 {
		t.Fatal("PUT 未发生")
	}
}

// 手误都能被纠正：重复斜杠、./..、误把文件名当目录。
func TestWebDAVEndpointPathCleanup(t *testing.T) {
	want := "https://dav.jianguoyun.com/dav/LocalPass/"
	cases := map[string]string{
		"https://dav.jianguoyun.com/dav//":          want,
		"https://dav.jianguoyun.com/dav/data.vault": want,
		"https://dav.jianguoyun.com/dav/./x/../":    want,
	}
	for in, want := range cases {
		p := &ProviderWebDAV{}
		if err := p.Authorize(map[string]string{"endpoint": in, "username": "u", "password": "p"}); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if p.endpoint != want {
			t.Errorf("%q → %q，期望 %q", in, p.endpoint, want)
		}
	}
}

// 中文目录要按百分号编码发出去，否则部分服务器会 404。
func TestWebDAVChinesePathEscaped(t *testing.T) {
	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": "https://dav.jianguoyun.com/dav/我的坚果云",
		"username": "u", "password": "p",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}
	if !strings.Contains(p.fileURL(), "%E6%88%91%E7%9A%84%E5%9D%9A%E6%9E%9C%E4%BA%91") {
		t.Errorf("中文目录未编码: %s", p.fileURL())
	}
	if !strings.HasSuffix(p.fileURL(), "/data.vault") {
		t.Errorf("文件名错误: %s", p.fileURL())
	}
}

// 服务商的 WebDAV 根是预置的，绝不能对它发 MKCOL：坚果云返回 403，
// 旧实现把这个 403 当成认证失败，于是「建目录」直接崩掉。
// 现在必须用 PROPFIND 探明存在性，根目录一个 MKCOL 都不该收到。
func TestWebDAVRootCollectionNeverMKCOL(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := newTestProvider(t, f) // endpoint = /dav/
	if err := p.UploadVault([]byte("payload")); err != nil {
		t.Fatalf("根目录上传失败: %v", err)
	}

	for _, req := range f.methods() {
		if req == "MKCOL /dav" || req == "MKCOL /dav/" {
			t.Fatalf("不应向预置根目录发 MKCOL，实际请求: %v", f.methods())
		}
	}
}

// 403 不是认证失败：不能让用户去改密码，也不能给出「应用密码已撤销」这种误导。
func TestWebDAV403IsNotAuthFailure(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := newTestProvider(t, f)
	// 只读目录：MKCOL 与 PUT 都 403
	f.mu.Lock()
	f.readOnly = true
	f.mu.Unlock()

	err := p.UploadVault([]byte("payload"))
	if err == nil {
		t.Fatal("只读目录应上传失败")
	}
	if errors.Is(err, ErrRemoteAuth) {
		t.Fatalf("403 被误判为认证失败，会误导用户改密码: %v", err)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("错误信息应包含状态码: %v", err)
	}
}

// 子目录位于预置根之下：根目录跳过、只建缺失的那一层。
func TestWebDAVUploadCreatesOnlyMissingLevels(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL() + "LocalPass/",
		"username": "user@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}
	if err := p.UploadVault([]byte("v")); err != nil {
		t.Fatalf("上传失败: %v", err)
	}

	var mkcol []string
	for _, r := range f.methods() {
		if strings.HasPrefix(r, "MKCOL ") {
			mkcol = append(mkcol, r)
		}
	}
	if len(mkcol) != 1 || strings.TrimSuffix(mkcol[0], "/") != "MKCOL /dav/LocalPass" {
		t.Fatalf("应只创建 /dav/LocalPass 一层，实际: %v", mkcol)
	}
	if got := f.get("/LocalPass/data.vault"); string(got) != "v" {
		t.Fatalf("文件未写到预期位置: %q", got)
	}
}

// 「诊断连接」只发只读请求，且要如实反映每一步的状态。
func TestWebDAVProbeSteps(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	p := newTestProvider(t, f)
	steps := p.Probe()
	if len(steps) != 3 {
		t.Fatalf("应有 3 步探测，实际 %d", len(steps))
	}
	if steps[0].Method != "OPTIONS" || steps[1].Method != "PROPFIND" || steps[2].Method != "HEAD" {
		t.Fatalf("探测顺序不符合预期: %+v", steps)
	}
	// 目录可访问 + 文件还没上传
	if steps[1].Status != http.StatusMultiStatus {
		t.Errorf("PROPFIND 目录应返回 207，实际 %d", steps[1].Status)
	}
	if steps[2].Status != http.StatusNotFound {
		t.Errorf("HEAD 未上传文件应返回 404，实际 %d", steps[2].Status)
	}
	for _, s := range steps {
		if s.Method == "MKCOL" || s.Method == "PUT" || s.Method == "DELETE" {
			t.Fatalf("诊断不应发写请求: %+v", s)
		}
	}
}

// 坚果云的 /dav/ 根目录可读不可写：只填根地址时应自动落到 /dav/LocalPass/，
// 用户自己填了子目录则完全尊重用户。
func TestWebDAVReadOnlyRootNormalize(t *testing.T) {
	cases := map[string]string{
		"https://dav.jianguoyun.com/dav/": "https://dav.jianguoyun.com/dav/LocalPass/",
		"https://dav.jianguoyun.com/dav":  "https://dav.jianguoyun.com/dav/LocalPass/",
		"https://dav.jianguoyun.com":      "https://dav.jianguoyun.com/dav/LocalPass/",
		// 用户自带子目录：完全尊重，不会被塞进 LocalPass/；Endpoint() 为请求用的编码形式
		"https://dav.jianguoyun.com/dav/我的备份/": "https://dav.jianguoyun.com/dav/%E6%88%91%E7%9A%84%E5%A4%87%E4%BB%BD/",
		"https://cloud.example.com/dav/":       "https://cloud.example.com/dav/", // 非坚果云不动
	}
	for in, want := range cases {
		p := &ProviderWebDAV{}
		if err := p.Authorize(map[string]string{"endpoint": in, "username": "u", "password": "p"}); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if p.Endpoint() != want {
			t.Errorf("%q → %q，期望 %q", in, p.Endpoint(), want)
		}
	}
}

// 复现坚果云真实行为：根目录 PUT 404，子目录 PUT 成功。
func TestWebDAVUploadsIntoContainerWhenRootNotWritable(t *testing.T) {
	old := readOnlyRootHosts
	readOnlyRootHosts = []string{"127.0.0.1"}
	defer func() { readOnlyRootHosts = old }()

	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()
	f.rootNotWritable = true

	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL(), // /dav/
		"username": "user@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}

	if err := p.UploadVault([]byte("payload")); err != nil {
		t.Fatalf("应自动写进 LocalPass/ 子目录，实际: %v", err)
	}
	if got := f.get("/LocalPass/data.vault"); string(got) != "payload" {
		t.Fatalf("文件不在 LocalPass/ 下: %q", got)
	}
	// 后续状态查询必须看同一个路径，否则同步会「上传成功、读取不到」
	if info, err := p.GetFileInfo(); err != nil || info.Size != int64(len("payload")) {
		t.Fatalf("GetFileInfo 应读到同一文件: info=%+v err=%v", info, err)
	}
}

// 坚果云对「父目录不存在」的文件请求返回 409（不是 404）。
// 只认 404 时，首次同步会被判为硬失败并回滚，根本走不到建目录那一步。
func TestWebDAV409MeansNotFound(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()
	f.conflictOnMissingParent = true

	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{
		"endpoint": f.URL() + "LocalPass/",
		"username": "user@example.com",
		"password": "app-pass",
	}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}

	if _, err := p.GetFileInfo(); !errors.Is(err, ErrRemoteFileNotFound) {
		t.Fatalf("409 应判为「文件尚不存在」，实际: %v", err)
	}
	if _, err := p.DownloadVault(); !errors.Is(err, ErrRemoteFileNotFound) {
		t.Fatalf("下载 409 应判为「文件尚不存在」，实际: %v", err)
	}

	if err := p.UploadVault([]byte("payload")); err != nil {
		t.Fatalf("首次上传应自动建目录并成功: %v", err)
	}
	if got := f.get("/LocalPass/data.vault"); string(got) != "payload" {
		t.Fatalf("文件未写到预期位置: %q", got)
	}
}

func TestNormalizeWebDAVConfigStripsEmbeddedCredentials(t *testing.T) {
	settings := map[string]string{
		"endpoint": "https://alice@example.com:super-secret@dav.example.com/dav/",
	}
	if err := NormalizeWebDAVConfig(settings); err != nil {
		t.Fatalf("应能从 URL 提取凭据: %v", err)
	}
	if strings.Contains(settings["endpoint"], "super-secret") || strings.Contains(settings["endpoint"], "alice@example.com:") {
		t.Fatalf("endpoint 仍残留内嵌凭据: %q", settings["endpoint"])
	}
	if settings["endpoint"] != "https://dav.example.com/dav/" {
		t.Fatalf("规范化后的 endpoint 不对: %q", settings["endpoint"])
	}
	if settings["username"] != "alice@example.com" || settings["password"] != "super-secret" {
		t.Fatalf("凭据未提取到独立字段: %+v", settings)
	}

	// 显式提供的独立凭据优先于 URL 中的凭据
	settings2 := map[string]string{
		"endpoint": "https://old:oldpass@dav.example.com/dav/",
		"username": "new",
		"password": "newpass",
	}
	if err := NormalizeWebDAVConfig(settings2); err != nil {
		t.Fatal(err)
	}
	if settings2["endpoint"] != "https://dav.example.com/dav/" || settings2["username"] != "new" || settings2["password"] != "newpass" {
		t.Fatalf("独立凭据应优先且 URL 应被剥离: %+v", settings2)
	}

	// 无效地址的错误信息不得回显密码
	err := NormalizeWebDAVConfig(map[string]string{
		"endpoint": "https://u:s3cr3t@",
	})
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("错误回显可能泄露凭据: %v", err)
	}
}

func TestAuthorizeStripsCredentialsFromEndpoint(t *testing.T) {
	f := newFakeWebDAV("user@example.com", "app-pass")
	defer f.Close()

	// 把 http://127.0.0.1:port 改成带 user:pass@ 的形式
	withUser := strings.Replace(f.URL(), "http://", "http://user@example.com:app-pass@", 1)
	p := &ProviderWebDAV{}
	if err := p.Authorize(map[string]string{"endpoint": withUser}); err != nil {
		t.Fatalf("Authorize 失败: %v", err)
	}
	if strings.Contains(p.Endpoint(), "app-pass") || p.Endpoint() != f.URL() {
		t.Fatalf("端点应剥离凭据并等于 %q，实际 %q", f.URL(), p.Endpoint())
	}
	if p.username != "user@example.com" || p.password != "app-pass" {
		t.Fatalf("凭据未正确提取: %q / %q", p.username, p.password)
	}
	if _, err := p.GetUserInfo(); err != nil {
		t.Fatalf("使用提取凭据应能正常访问: %v", err)
	}
}
