package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func allowTestHost(c *UpdateChecker, srv *httptest.Server) {
	c.AllowedDownloadHosts = []string{strings.TrimPrefix(srv.URL, "http://")}
}

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
		why                string
	}{
		{"2.2.1", "2.2.0", true, "补丁版本"},
		{"2.3.0", "2.2.9", true, "次版本"},
		{"3.0.0", "2.99.99", true, "主版本"},
		{"v2.2.0", "2.2.0", false, "同版本带 v"},
		{"2.2.0", "2.2.0", false, "完全相同"},
		{"2.1.9", "2.2.0", false, "更旧"},
		{"2.2.0-beta.1", "2.1.0", true, "预发布后缀只比主版本"},
		{"", "2.2.0", false, "空版本不提醒"},
		{"2.2", "2.2.0", false, "两段式等价于 x.y.0"},
		{"2.2.1", "", false, "本机版本不可解析时不提醒"},
		{"abc", "2.2.0", false, "非法候选版本"},
	}
	for _, c := range cases {
		if got := IsNewer(c.candidate, c.current); got != c.want {
			t.Errorf("IsNewer(%q,%q)=%v，期望 %v（%s）", c.candidate, c.current, got, c.want, c.why)
		}
	}
}

// fakeGitHub 起一个假 GitHub：/repos/o/r/releases/latest 返回给定 JSON。
func fakeGitHub(t *testing.T, rel map[string]any) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path != "/repos/"+UpdateRepo+"/releases/latest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rel)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func newerRelease(tag string) map[string]any {
	return map[string]any{
		"tag_name":     tag,
		"name":         "LocalPass " + tag,
		"body":         "### 下载\n\n一些说明",
		"html_url":     "https://github.com/" + UpdateRepo + "/releases/tag/" + tag,
		"published_at": "2026-12-12T00:00:00Z",
		"assets": []map[string]any{
			{"name": "LocalPass-2.2.1-universal.dmg", "browser_download_url": "http://x/a.dmg", "size": 1024},
			{"name": "LocalPass-Extension-2.2.1.zip", "browser_download_url": "http://x/e.zip", "size": 64},
		},
	}
}

func TestUpdateCheckerReportsNewer(t *testing.T) {
	srv, hits := fakeGitHub(t, newerRelease("v2.2.1"))
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL

	info := c.Check(true)
	if info.Error != "" {
		t.Fatalf("不应有错误: %s", info.Error)
	}
	if !info.HasUpdate || info.Latest != "2.2.1" {
		t.Fatalf("应提示 2.2.1 可用，实际 %+v", info)
	}
	if info.PageURL == "" || len(info.Assets) != 2 {
		t.Fatalf("发布页/资产没有解析出来: %+v", info)
	}

	// 缓存命中：再查一次不该再打网络
	_ = c.Check(false)
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Fatalf("缓存未生效，请求了 %d 次", got)
	}
	// force 应绕过缓存
	_ = c.Check(true)
	if got := atomic.LoadInt32(hits); got != 2 {
		t.Fatalf("force 应重新请求，实际 %d 次", got)
	}
}

func TestUpdateCheckerNoUpdate(t *testing.T) {
	for _, tag := range []string{"v2.2.0", "v2.1.18"} {
		srv, _ := fakeGitHub(t, newerRelease(tag))
		c := NewUpdateChecker("2.2.0")
		c.BaseURL = srv.URL
		info := c.Check(true)
		if info.HasUpdate {
			t.Fatalf("%s 不该被判为新版本: %+v", tag, info)
		}
	}
}

func TestUpdateCheckerErrorsAreQuiet(t *testing.T) {
	cases := []struct {
		status int
		body   string
		rel    map[string]any
	}{
		{http.StatusNotFound, "", nil},
		{http.StatusForbidden, "", nil},
		{http.StatusTooManyRequests, "", nil},
		{http.StatusInternalServerError, "", nil},
		{http.StatusOK, "not json", nil},
		{http.StatusOK, "", map[string]any{"tag_name": "v2.3.0", "prerelease": true}},
		{http.StatusOK, "", map[string]any{"tag_name": "v2.3.0", "draft": true}},
	}
	for i, cse := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(cse.status)
			if cse.rel != nil {
				_ = json.NewEncoder(w).Encode(cse.rel)
				return
			}
			_, _ = w.Write([]byte(cse.body))
		}))
		chk := NewUpdateChecker("2.2.0")
		chk.BaseURL = srv.URL
		info := chk.Check(true)
		srv.Close()

		if info.HasUpdate {
			t.Errorf("case %d: 失败时不应提示更新", i)
		}
		if info.Error == "" {
			t.Errorf("case %d: 应带回可展示的原因", i)
		}
		if info.Current != "2.2.0" {
			t.Errorf("case %d: 当前版本不应丢失", i)
		}
	}
}

func TestUpdateCheckerDisabledByEnv(t *testing.T) {
	t.Setenv("LOCALPASS_NO_UPDATE_CHECK", "1")
	srv, hits := fakeGitHub(t, newerRelease("v9.9.9"))
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL

	info := c.Check(true)
	if !info.Disabled || info.HasUpdate {
		t.Fatalf("环境变量应彻底关掉检查: %+v", info)
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Fatal("关掉后不应发起任何请求")
	}
}

func TestUpdateCheckerCacheExpires(t *testing.T) {
	srv, hits := fakeGitHub(t, newerRelease("v2.2.1"))
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL
	now := time.Now()
	c.Now = func() time.Time { return now }

	_ = c.Check(false)
	now = now.Add(updateCacheTTL + time.Second)
	_ = c.Check(false)
	if got := atomic.LoadInt32(hits); got != 2 {
		t.Fatalf("缓存过期后应重新请求，实际 %d 次", got)
	}
}

func TestPickAsset(t *testing.T) {
	assets := []UpdateAsset{
		{Name: "LocalPass-2.2.1-universal.dmg", URL: "u1"},
		{Name: "LocalPass-2.2.1-windows-amd64-setup.exe", URL: "u2"},
		{Name: "localpass_2.2.1_amd64.deb", URL: "u3"},
		{Name: "SHA256SUMS", URL: "u4"},
	}
	for goos, want := range map[string]string{
		"darwin":  "LocalPass-2.2.1-universal.dmg",
		"windows": "LocalPass-2.2.1-windows-amd64-setup.exe",
		"linux":   "localpass_2.2.1_amd64.deb",
	} {
		got, ok := PickAsset(assets, goos)
		if !ok || got.Name != want {
			t.Errorf("%s 应选 %s，实际 %+v ok=%v", goos, want, got, ok)
		}
	}
	if _, ok := PickAsset(assets, "freebsd"); ok {
		t.Error("未知平台不该选任何资产")
	}
	if _, ok := PickAsset(nil, "darwin"); ok {
		t.Error("空列表不该选任何资产")
	}
}

// downloadServer 提供资产与校验和。
func downloadServer(t *testing.T, body []byte, corruptSum bool) (*httptest.Server, UpdateInfo) {
	t.Helper()
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	if corruptSum {
		want = strings.Repeat("0", 64)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.dmg":
			_, _ = w.Write(body)
		case "/SHA256SUMS":
			fmt.Fprintf(w, "%s  LocalPass-2.2.1-universal.dmg\n", want)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, UpdateInfo{
		Current: "2.2.0",
		Latest:  "2.2.1",
		Assets: []UpdateAsset{
			{Name: "LocalPass-2.2.1-universal.dmg", URL: srv.URL + "/a.dmg", Size: int64(len(body))},
			{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS"},
		},
	}
}

func TestDownloadVerifiesChecksum(t *testing.T) {
	payload := []byte("fake dmg content")
	srv, info := downloadServer(t, payload, false)
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL
	allowTestHost(c, srv)
	dir := t.TempDir()

	// 明确按 darwin 选资产：CI 跑在 Linux 上，按 runtime.GOOS 会挑不到 dmg
	out, err := c.downloadFor(info, dir, "darwin")
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if !out.Verified {
		t.Error("应标记为已校验")
	}
	data, err := os.ReadFile(out.Path)
	if err != nil || string(data) != string(payload) {
		t.Fatalf("文件内容不对: err=%v", err)
	}
	if _, err := os.Stat(out.Path + ".part"); err == nil {
		t.Error("临时文件应已清理")
	}
}

func TestDownloadRejectsBadChecksum(t *testing.T) {
	srv, info := downloadServer(t, []byte("fake dmg content"), true)
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL
	allowTestHost(c, srv)
	dir := t.TempDir()

	if _, err := c.downloadFor(info, dir, "darwin"); err == nil {
		t.Fatal("校验和不符时应报错")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("校验失败后不该留下文件，实际 %d 个", len(entries))
	}
}

func TestDownloadWithoutMatchingAsset(t *testing.T) {
	c := NewUpdateChecker("2.2.0")
	onlyDmg := []UpdateAsset{{Name: "LocalPass-2.2.1-universal.dmg", URL: "https://example.invalid/a.dmg"}}

	// 平台不匹配时应当在发请求之前就拒绝
	if _, err := c.downloadFor(UpdateInfo{Latest: "2.2.1", Assets: onlyDmg}, t.TempDir(), "windows"); err == nil ||
		!strings.Contains(err.Error(), "当前平台") {
		t.Fatalf("无匹配资产时应报平台不支持，实际 %v", err)
	}
	if _, err := c.downloadFor(UpdateInfo{Latest: "2.2.1"}, t.TempDir(), "darwin"); err == nil {
		t.Fatal("资产列表为空时应报错")
	}
	// 缺版本号
	if _, err := c.downloadFor(UpdateInfo{Assets: onlyDmg}, t.TempDir(), "darwin"); err == nil {
		t.Fatal("缺版本号时应报错")
	}
}

// TestUpdateCheckerLiveGitHub 打真实 GitHub：验证线上 JSON 的字段名与解析一致。
//
// 默认跳过——CI 不该依赖外网；手动跑：
//
//	LOCALPASS_NET_TEST=1 go test -run TestUpdateCheckerLiveGitHub -v ./core
func TestUpdateCheckerLiveGitHub(t *testing.T) {
	if os.Getenv("LOCALPASS_NET_TEST") != "1" {
		t.Skip("需要联网，设 LOCALPASS_NET_TEST=1 才跑")
	}
	// 用一个更旧的当前版本，保证能观察到 HasUpdate 分支
	c := NewUpdateChecker("2.1.0")
	info := c.Check(true)
	if info.Error != "" {
		t.Fatalf("线上查询失败: %s", info.Error)
	}
	if info.Latest == "" || !info.HasUpdate {
		t.Fatalf("应识别到比 2.1.0 更新的版本: %+v", info)
	}
	if info.PageURL == "" || info.PublishedAt == "" {
		t.Fatalf("发布页/时间未解析: %+v", info)
	}
	asset, ok := PickAsset(info.Assets, "darwin")
	if !ok {
		t.Fatalf("资产里没有 dmg: %+v", info.Assets)
	}
	t.Logf("latest=%s dmg=%s notes=%d 字", info.Latest, asset.Name, len([]rune(info.Notes)))
}

// 进度回调要单调递增，并且最后一定到齐。
func TestDownloadReportsProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 512*1024)
	srv, info := downloadServer(t, payload, false)
	c := NewUpdateChecker("2.2.0")
	c.BaseURL = srv.URL
	allowTestHost(c, srv)

	var samples []int64
	c.OnProgress = func(received, total int64) { samples = append(samples, received) }

	if _, err := c.downloadFor(info, t.TempDir(), "darwin"); err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if len(samples) == 0 {
		t.Fatal("应至少回调一次进度")
	}
	for i := 1; i < len(samples); i++ {
		if samples[i] < samples[i-1] {
			t.Fatalf("进度不应回退: %v", samples)
		}
	}
	if got := samples[len(samples)-1]; got != int64(len(payload)) {
		t.Fatalf("最终进度应为 %d，实际 %d", len(payload), got)
	}
}

// TestUpdateDownloadLive 真实下载当前平台的安装包并核对校验和。
//
// 约十几 MB，默认跳过；手动跑：
//
//	LOCALPASS_NET_TEST=1 go test -run TestUpdateDownloadLive -v ./core
func TestUpdateDownloadLive(t *testing.T) {
	if os.Getenv("LOCALPASS_NET_TEST") != "1" {
		t.Skip("需要联网，设 LOCALPASS_NET_TEST=1 才跑")
	}
	c := NewUpdateChecker("2.1.0")
	info := c.Check(true)
	if info.Error != "" || !info.HasUpdate {
		t.Fatalf("线上查询失败: %+v", info)
	}
	out, err := c.Download(info, t.TempDir())
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	st, err := os.Stat(out.Path)
	if err != nil || st.Size() != out.Size {
		t.Fatalf("文件大小与下载结果不一致: %v", err)
	}
	if !out.Verified {
		t.Fatal("应通过 SHA256SUMS 校验")
	}
	t.Logf("下载 %s（%.1f MB，已验证）", out.AssetName, float64(out.Size)/(1<<20))
}

// signedDownloadServer 提供可指定 SHA256SUMS 文本与签名的假 Release 资产服务。
func signedDownloadServer(t *testing.T, body []byte, sumsText string, sig []byte) (*httptest.Server, UpdateInfo) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.dmg":
			_, _ = w.Write(body)
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			_, _ = w.Write(sig)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, UpdateInfo{
		Current: "2.2.0",
		Latest:  "2.2.1",
		Assets: []UpdateAsset{
			{Name: "LocalPass-2.2.1-universal.dmg", URL: srv.URL + "/a.dmg", Size: int64(len(body))},
			{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS"},
			{Name: "SHA256SUMS.sig", URL: srv.URL + "/SHA256SUMS.sig"},
		},
	}
}

func TestDownloadRejectsMissingChecksums(t *testing.T) {
	body := []byte("unsigned dmg content")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.dmg" {
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	info := UpdateInfo{
		Latest: "2.2.1",
		Assets: []UpdateAsset{{Name: "LocalPass-2.2.1-universal.dmg", URL: srv.URL + "/a.dmg"}},
	}
	c := NewUpdateChecker("2.2.0")
	allowTestHost(c, srv)
	dir := t.TempDir()

	if _, err := c.downloadFor(info, dir, "darwin"); err == nil {
		t.Fatal("缺少 SHA256SUMS 时必须硬失败，不能再降级为无校验下载")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("拒绝下载后不应留下文件，实际 %d 个", len(entries))
	}
}

func TestDownloadRejectsUntrustedHost(t *testing.T) {
	body := []byte("fake dmg")
	srv, info := downloadServer(t, body, false)
	info.Assets[0].URL = "https://evil.example.org/a.dmg"
	c := NewUpdateChecker("2.2.0")
	allowTestHost(c, srv)

	if _, err := c.downloadFor(info, t.TempDir(), "darwin"); err == nil ||
		!strings.Contains(err.Error(), "可信主机") {
		t.Fatalf("非白名单主机应被拒绝，实际 %v", err)
	}
}

func TestDownloadSignatureTrustRoot(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("signed dmg content")
	sum := sha256.Sum256(body)
	sumsText := fmt.Sprintf("%s  LocalPass-2.2.1-universal.dmg\n", hex.EncodeToString(sum[:]))
	sig := ed25519.Sign(priv, []byte(sumsText))

	srv, info := signedDownloadServer(t, body, sumsText, sig)

	// 正确公钥：验签通过，下载成功
	c := NewUpdateChecker("2.2.0")
	c.SigningPubKey = pub
	allowTestHost(c, srv)
	out, err := c.downloadFor(info, t.TempDir(), "darwin")
	if err != nil {
		t.Fatalf("有效签名应通过: %v", err)
	}
	if !out.Verified {
		t.Error("应标记为已校验")
	}

	// 公钥不匹配：验签失败，且不落盘
	dir := t.TempDir()
	bad := NewUpdateChecker("2.2.0")
	bad.SigningPubKey = otherPub
	allowTestHost(bad, srv)
	if _, err := bad.downloadFor(info, dir, "darwin"); err == nil ||
		!strings.Contains(err.Error(), "签名验证失败") {
		t.Fatalf("错误公钥应被拒绝，实际 %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("验签失败后不应留下文件，实际 %d 个", len(entries))
	}

	// 启用信任根但缺少签名文件：硬失败
	noSig := info
	noSig.Assets = info.Assets[:2]
	if _, err := bad.downloadFor(noSig, dir, "darwin"); err == nil {
		t.Fatal("启用签名公钥后缺少 SHA256SUMS.sig 必须硬失败")
	}
}

func TestSafeAssetName(t *testing.T) {
	for _, name := range []string{
		"LocalPass-2.2.1-universal.dmg",
		"LocalPass-2.2.1-windows-amd64-setup.exe",
		"localpass_2.2.1_amd64.deb",
	} {
		if !safeAssetName(name) {
			t.Errorf("合法资产名被拒绝: %q", name)
		}
	}
	for _, name := range []string{
		"", ".", "..", "../evil.exe", "a&calc.exe", "a|b.exe",
		"a%COMSPEC%b.exe", "a(b).exe", "a^b.exe", "a b.exe",
		strings.Repeat("a", 129) + ".exe",
	} {
		if safeAssetName(name) {
			t.Errorf("危险资产名被放行: %q", name)
		}
	}
}

func TestDownloadRejectsUnsafeAssetName(t *testing.T) {
	srv, info := downloadServer(t, []byte("fake dmg"), false)
	info.Assets[0].Name = "LocalPass&calc.dmg"
	c := NewUpdateChecker("2.2.0")
	allowTestHost(c, srv)
	dir := t.TempDir()

	if _, err := c.downloadFor(info, dir, "darwin"); err == nil ||
		!strings.Contains(err.Error(), "名称不合法") {
		t.Fatalf("含 shell 元字符的资产名应被拒绝，实际 %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("拒绝后不应留下文件，实际 %d 个", len(entries))
	}
}
