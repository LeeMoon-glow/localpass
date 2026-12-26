package core

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// 域名匹配必须是「同站或父子域」，不能是子串包含：
// 否则 evil-example.com 会把 example.com 的条目也列出来（钓鱼站白拿密码）。
func TestHostMatches(t *testing.T) {
	cases := []struct {
		domain string
		url    string
		want   bool
	}{
		{"example.com", "https://example.com/login", true},
		{"example.com", "https://www.example.com", true},
		{"mail.example.com", "https://example.com", true},
		{"example.com", "https://mail.example.com/inbox", true},
		{"example.com", "https://evil-example.com", false},
		{"example.com", "https://example.com.evil.net", false},
		{"example.com", "https://notexample.com", false},
		{"example.com", "", false},
		{"", "https://example.com", false},
		// 公共后缀不能当查询条件：否则 ?domain=com 能把该后缀下的条目一次列走
		{"com", "https://example.com", false},
		{"co.uk", "https://example.co.uk", false},
		{"io", "https://x.io", false},
		// 旧手写黑名单遗漏的托管平台 / 国家二级后缀 / PSL 私有段
		{"github.io", "https://alice.github.io", false},
		{"pages.dev", "https://x.pages.dev", false},
		{"vercel.app", "https://x.vercel.app", false},
		{"netlify.app", "https://x.netlify.app", false},
		{"appspot.com", "https://x.appspot.com", false},
		{"s3.amazonaws.com", "https://mybucket.s3.amazonaws.com", false},
		{"com.hk", "https://example.com.hk", false},
		{"co.id", "https://example.co.id", false},
		{"com.br", "https://example.com.br", false},
		// 同一可注册域内的子域仍可正常匹配；不同注册域不得互串
		{"alice.github.io", "https://foo.alice.github.io", true},
		{"alice.github.io", "https://bob.github.io", false},
		{"example.co.uk", "https://shop.example.co.uk", true},
		{"a.example.co.uk", "https://b.example.co.uk", false},
		// IP 字面量仅精确匹配
		{"127.0.0.1", "http://127.0.0.1:8080", true},
		{"127.0.0.1", "http://1.127.0.0.1", false},
		{"127.0.0.1", "https://example.com", false},
		// 畸形输入
		{"example.com.", "https://example.com", true},
		{"", "", false},
	}
	for _, c := range cases {
		if got := hostMatches(c.domain, c.url); got != c.want {
			t.Errorf("hostMatches(%q, %q) = %v, want %v", c.domain, c.url, got, c.want)
		}
	}
}

// isPublicSuffix 必须覆盖完整 PSL，而不只是常见几个后缀。
func TestIsPublicSuffix(t *testing.T) {
	for _, host := range []string{
		"", "com", "co.uk", "github.io", "pages.dev", "vercel.app", "web.app",
		"herokuapp.com", "azurewebsites.net", "cloudfront.net", "appspot.com",
		"s3.amazonaws.com", "com.hk", "co.id", "com.cn", "blogspot.com", "github.io.",
		"xn--fiqs8s", // .中国 的 punycode 顶级域
	} {
		if !isPublicSuffix(host) {
			t.Errorf("isPublicSuffix(%q) = false, want true", host)
		}
	}
	for _, host := range []string{
		"example.com", "alice.github.io", "example.co.uk", "foo.pages.dev",
		"mybucket.s3.amazonaws.com", "example.xn--fiqs8s",
	} {
		if isPublicSuffix(host) {
			t.Errorf("isPublicSuffix(%q) = true, want false", host)
		}
	}
}

// 公共后缀查询在 HTTP 层必须拿不到任何条目，避免一次拖走整个托管后缀下的凭据。
func TestGetPasswordsRejectsPublicSuffixQuery(t *testing.T) {
	s := newTestServer([]PasswordItem{
		{ID: "1", URL: "https://alice.github.io", Password: "pw1"},
		{ID: "2", URL: "https://bob.github.io", Password: "pw2"},
		{ID: "3", URL: "https://foo.alice.github.io", Password: "pw3"},
	})
	for _, q := range []string{"github.io", "io", "com"} {
		rec := httptest.NewRecorder()
		s.handleGetPasswords(rec, httptest.NewRequest("GET", "/api/passwords?domain="+q, nil))
		if rec.Code != 200 {
			t.Fatalf("domain=%s 应返回 200，实际 %d", q, rec.Code)
		}
		var got []PasswordItem
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("公共后缀 %q 不应返回任何条目，实际 %d 条", q, len(got))
		}
	}

	rec := httptest.NewRecorder()
	s.handleGetPasswords(rec, httptest.NewRequest("GET", "/api/passwords?domain=alice.github.io", nil))
	var got []PasswordItem
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("alice.github.io 应只命中自身与其子域（2 条），实际 %d 条", len(got))
	}
	for _, it := range got {
		if it.ID == "2" {
			t.Fatal("兄弟站点 bob.github.io 不应被返回")
		}
	}
}

func newTestServer(items []PasswordItem) *LocalServer {
	return NewLocalServer(func() ([]PasswordItem, error) { return items, nil }, nil, nil)
}

// 不带 domain 就不再返回整库：任何能连到本机端口的程序都不该一次拿到全部密码。
func TestGetPasswordsRequiresDomain(t *testing.T) {
	s := newTestServer([]PasswordItem{{ID: "1", URL: "https://example.com", Password: "pw"}})
	rec := httptest.NewRecorder()
	s.handleGetPasswords(rec, httptest.NewRequest("GET", "/api/passwords", nil))
	if rec.Code != 400 {
		t.Fatalf("应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetPasswordsFiltersByHost(t *testing.T) {
	s := newTestServer([]PasswordItem{
		{ID: "1", URL: "https://example.com", Username: "a", Password: "pw"},
		{ID: "2", URL: "https://mail.example.com", Username: "b", Password: "pw2"},
		{ID: "3", URL: "https://evil-example.com", Username: "c", Password: "pw3"},
	})

	rec := httptest.NewRecorder()
	s.handleGetPasswords(rec, httptest.NewRequest("GET", "/api/passwords?domain=example.com", nil))
	if rec.Code != 200 {
		t.Fatalf("应返回 200，实际 %d", rec.Code)
	}
	var got []PasswordItem
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应只返回同站条目（example.com 及其子域），实际 %d 条", len(got))
	}
	for _, it := range got {
		if it.ID == "3" {
			t.Fatal("相似域名（evil-example.com）的条目不应被返回")
		}
	}
}

// 扩展写入失败必须留痕：否则「页面说已保存、库里没有」就永远查不到现场。
func TestSavePasswordFailureIsAudited(t *testing.T) {
	cfg := &Config{EnableAuditLog: true}
	am := NewAuditManager(cfg, filepath.Join(t.TempDir(), "audit.json"))
	s := NewLocalServer(
		func() ([]PasswordItem, error) { return nil, nil },
		func(PasswordItem) error { return errors.New("vault is locked") },
		am,
	)

	body := `{"url":"https://example.com","username":"u","password":"p"}`
	rec := httptest.NewRecorder()
	s.handleSavePassword(rec, httptest.NewRequest("POST", "/api/save", strings.NewReader(body)))
	if rec.Code != 500 {
		t.Fatalf("写入失败应返回 500，实际 %d", rec.Code)
	}

	logs := am.GetLogs()
	if len(logs) == 0 {
		t.Fatal("失败未记入审计")
	}
	last := logs[len(logs)-1]
	if last.Status != "FAILED" || !strings.Contains(last.Reason, "locked") {
		t.Fatalf("审计内容不对: %+v", last)
	}
}
