package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func guardStatus(s *LocalServer, method, path, origin, token string) int {
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(method, path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("X-LocalPass-Token", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

// 数据接口必须「扩展来源 + 正确令牌」同时满足。
func TestServerGuardRequiresTokenAndExtensionOrigin(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return "tok" }}

	if code := guardStatus(s, "GET", "/api/passwords", "chrome-extension://abcdef", "tok"); code != http.StatusOK {
		t.Fatalf("扩展 + 正确令牌应放行，实际 %d", code)
	}
	if code := guardStatus(s, "GET", "/api/passwords", "chrome-extension://abcdef", ""); code != http.StatusUnauthorized {
		t.Fatalf("缺令牌应 401，实际 %d", code)
	}
	if code := guardStatus(s, "GET", "/api/passwords", "chrome-extension://abcdef", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("错误令牌应 401，实际 %d", code)
	}
	// 网页来源即使拿到令牌也不放行：令牌不该出现在网页里，这里只是纵深防御
	if code := guardStatus(s, "GET", "/api/passwords", "https://evil.example", "tok"); code != http.StatusForbidden {
		t.Fatalf("网页来源应 403，实际 %d", code)
	}
	// 预检只对扩展放行
	if code := guardStatus(s, "OPTIONS", "/api/passwords", "chrome-extension://abcdef", ""); code != http.StatusNoContent {
		t.Fatalf("扩展预检应 204，实际 %d", code)
	}
	if code := guardStatus(s, "OPTIONS", "/api/passwords", "https://evil.example", ""); code != http.StatusForbidden {
		t.Fatalf("网页预检应 403，实际 %d", code)
	}
}

// /api/status 不要求令牌（扩展要能探测桌面端是否在跑），但同样挡网页来源。
func TestServerGuardStatusIsOpenButNotForWeb(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return "tok" }}

	if code := guardStatus(s, "GET", "/api/status", "", ""); code != http.StatusOK {
		t.Fatalf("本地无 Origin 的 status 应放行，实际 %d", code)
	}
	if code := guardStatus(s, "GET", "/api/status", "chrome-extension://abcdef", ""); code != http.StatusOK {
		t.Fatalf("扩展的 status 应放行，实际 %d", code)
	}
	if code := guardStatus(s, "GET", "/api/status", "https://evil.example", ""); code != http.StatusForbidden {
		t.Fatalf("网页的 status 应 403，实际 %d", code)
	}
}

// 未配置令牌时必须一律拒绝，绝不能退化成「无鉴权」。
func TestServerGuardWithoutTokenDeniesAll(t *testing.T) {
	s := &LocalServer{}
	if code := guardStatus(s, "GET", "/api/passwords", "chrome-extension://abcdef", ""); code != http.StatusUnauthorized {
		t.Fatalf("无令牌配置应 401，实际 %d", code)
	}
	if code := guardStatus(s, "POST", "/api/save", "chrome-extension://abcdef", ""); code != http.StatusUnauthorized {
		t.Fatalf("写入接口也应收紧，实际 %d", code)
	}
}

// 扩展自报版本要被记录，且能判断是否落后于桌面端内嵌的那份。
func TestExtensionClientVersionTracking(t *testing.T) {
	s := NewLocalServer(func() ([]PasswordItem, error) { return nil, nil }, nil, nil)

	if got := s.ExtensionClient("2.1.5"); got.Version != "" || got.Outdated {
		t.Fatalf("未接入时不应有版本/不应判旧: %+v", got)
	}

	s.noteExtensionVersion("2.1.4")
	got := s.ExtensionClient("2.1.5")
	if got.Version != "2.1.4" || got.Current != "2.1.5" || !got.Outdated || got.SeenAt == 0 {
		t.Fatalf("落后版本应标记 outdated: %+v", got)
	}

	s.noteExtensionVersion("2.1.5")
	if s.ExtensionClient("2.1.5").Outdated {
		t.Fatal("版本一致时不应判旧")
	}
}

// 版本头只采信通过准入的请求：伪造的请求不能污染这个状态。
func TestExtensionVersionHeaderRequiresAuth(t *testing.T) {
	s := NewLocalServer(func() ([]PasswordItem, error) { return nil, nil }, nil, nil)
	s.TokenFunc = func() string { return "right-token" }

	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))

	// 无令牌：应被拒，且不记录版本
	req := httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil)
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	req.Header.Set("X-LocalPass-Ext-Version", "9.9.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("缺令牌应 401，实际 %d", rec.Code)
	}
	if s.ExtensionClient("2.1.5").Version != "" {
		t.Fatal("未授权请求不应写入版本")
	}

	// 带令牌：记录
	req2 := httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil)
	req2.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	req2.Header.Set("X-LocalPass-Token", "right-token")
	req2.Header.Set("X-LocalPass-Ext-Version", "2.1.5")
	h.ServeHTTP(httptest.NewRecorder(), req2)
	if got := s.ExtensionClient("2.1.5"); got.Version != "2.1.5" {
		t.Fatalf("授权请求应记录版本: %+v", got)
	}
}
