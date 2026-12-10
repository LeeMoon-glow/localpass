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
	}
	for _, c := range cases {
		if got := hostMatches(c.domain, c.url); got != c.want {
			t.Errorf("hostMatches(%q, %q) = %v, want %v", c.domain, c.url, got, c.want)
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
