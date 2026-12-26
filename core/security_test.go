package core

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 准入失败必须留下「谁、什么时候、用什么 UA、试了哪个接口、令牌处于什么状态」。
// 只记一行 denied 的话，事后根本没法判断是本机某个程序在试，还是网页在扫。
func TestDenyRecordsRequesterDetail(t *testing.T) {
	cfg := &Config{EnableAuditLog: true}
	am := NewAuditManager(cfg, filepath.Join(t.TempDir(), "audit.json"))
	s := &LocalServer{TokenFunc: func() string { return "right-token" }, AuditManager: am}

	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))

	req := httptest.NewRequest("POST", "/api/save", strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:61555"
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) sneaky-probe/1.0")
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("网页来源应 403，实际 %d", rec.Code)
	}

	logs := am.GetLogs()
	if len(logs) == 0 {
		t.Fatal("被拒请求没有写入审计日志")
	}
	detail := logs[0].Reason
	for _, want := range []string{"127.0.0.1:61555", "https://evil.example", "sneaky-probe", "POST", "/api/save", "令牌=缺失"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("审计详情缺少 %q：%s", want, detail)
		}
	}
	if strings.Contains(detail, "203.0.113.99") {
		t.Fatalf("审计详情不应采信伪造的 X-Forwarded-For：%s", detail)
	}
}

// X-Forwarded-For 由客户端任意伪造，审计来源只能取真实连接对端。
func TestClientAddrIgnoresForwardedFor(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/passwords", nil)
	req.RemoteAddr = "127.0.0.1:61555"
	req.Header.Set("X-Forwarded-For", "203.0.113.7, 198.51.100.9")
	req.Header.Set("X-Real-IP", "192.0.2.44")
	if got := clientAddr(req); got != "127.0.0.1:61555" {
		t.Fatalf("应只采信连接对端，实际 %q", got)
	}
	if got := clientAddr(nil); got != "" {
		t.Fatalf("nil 请求应返回空串，实际 %q", got)
	}
}

func TestAuthFailureDetailUsesRealAddrWhenXFFSpoofed(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil)
	req.RemoteAddr = "127.0.0.1:60123"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	req.Header.Set("X-Real-IP", "192.0.2.44")
	sum := newAuthFailure(req, "来源被拒", "缺失", time.Now().UnixMilli())
	detail := sum.Detail()
	if !strings.Contains(detail, "127.0.0.1:60123") ||
		strings.Contains(detail, "203.0.113.99") || strings.Contains(detail, "192.0.2.44") {
		t.Fatalf("审计来源应为真实连接地址且不含伪造代理头：%s", detail)
	}
}

// 连发的探测要聚合成一条告警，而不是每个请求弹一次；聚合结果里的次数要如实统计。
func TestAuthFailureAlertAggregates(t *testing.T) {
	var (
		mu    sync.Mutex
		got   []AuthFailureSummary
		ready = make(chan struct{}, 1)
	)
	s := &LocalServer{TokenFunc: func() string { return "right-token" }, alertDelay: 30 * time.Millisecond}
	s.AlertFunc = func(sum AuthFailureSummary) {
		mu.Lock()
		got = append(got, sum)
		mu.Unlock()
		select {
		case ready <- struct{}{}:
		default:
		}
	}

	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil)
		req.RemoteAddr = "127.0.0.1:52001"
		req.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
		req.Header.Set("User-Agent", "probe/2.0")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("告警没有回调")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("连发 3 次应聚合成 1 条告警，实际 %d 条", len(got))
	}
	sum := got[0]
	if sum.Count != 3 {
		t.Fatalf("告警次数应为 3，实际 %d", sum.Count)
	}
	if sum.TokenState != "缺失" {
		t.Fatalf("令牌状态应为「缺失」，实际 %q", sum.TokenState)
	}
	for _, want := range []string{"127.0.0.1:52001", "probe/2.0", "/api/passwords"} {
		if !strings.Contains(sum.Detail(), want) {
			t.Fatalf("告警详情缺少 %q：%s", want, sum.Detail())
		}
	}
}

// 令牌带错时状态要说「不匹配」，和「缺失」分开，便于判断是配置问题还是有人在猜。
func TestTokenStateDistinguishesMissingAndMismatch(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return "right-token" }}

	missing := httptest.NewRequest("GET", "/api/passwords", nil)
	if got := s.tokenStateFor(missing); got != "缺失" {
		t.Fatalf("未带令牌应为「缺失」，实际 %q", got)
	}
	wrong := httptest.NewRequest("GET", "/api/passwords", nil)
	wrong.Header.Set("X-LocalPass-Token", "nope")
	if got := s.tokenStateFor(wrong); got != "不匹配" {
		t.Fatalf("错误令牌应为「不匹配」，实际 %q", got)
	}
	// 令牌正确但来源不是扩展：403，同样要能看出来
	ok := httptest.NewRequest("GET", "/api/passwords", nil)
	ok.Header.Set("X-LocalPass-Token", "right-token")
	if got := s.tokenStateFor(ok); !strings.Contains(got, "有效") {
		t.Fatalf("正确令牌应标记为有效，实际 %q", got)
	}
}

// 没有配置告警回调（服务模式）时不能 panic，也不应留下未交付的定时器。
func TestAuthFailureWithoutAlertFuncIsSafe(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return "tok" }, alertDelay: 10 * time.Millisecond}
	h := s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	req := httptest.NewRequest("GET", "/api/passwords", nil)
	req.Header.Set("Origin", "chrome-extension://abc")
	h.ServeHTTP(httptest.NewRecorder(), req)
	time.Sleep(40 * time.Millisecond)

	s.alertMu.Lock()
	defer s.alertMu.Unlock()
	if s.alertSum != nil || s.alertTimer != nil {
		t.Fatal("告警交付后不应残留状态")
	}
}
