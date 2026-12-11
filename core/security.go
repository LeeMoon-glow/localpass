package core

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// AuthFailureSummary 聚合同一时间窗内的准入失败，用于「有认证失败就提醒用户」。
//
// 单独抽样一次失败就弹窗会被扫描器刷屏：本机端口上的探测往往是连发的。
// 这里把首次失败后 3 秒内的事件合并成一条，告警里带总次数与最近一次的详情。
type AuthFailureSummary struct {
	Count      int    `json:"count"`
	Reason     string `json:"reason"`
	RemoteAddr string `json:"remoteAddr"`
	Origin     string `json:"origin"`
	UserAgent  string `json:"userAgent"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	TokenState string `json:"tokenState"`
	First      int64  `json:"first"`
	Last       int64  `json:"last"`
}

const (
	// 告警去抖窗口：首次失败后等这么久再报，把连发的探测合成一条。
	alertDebounce = 3 * time.Second
	// 审计日志里的 UA 截断长度，避免长 UA 把日志行撑爆。
	maxUserAgentLen = 180
)

// Detail 拼出可写进审计日志的一行详情。
func (s *AuthFailureSummary) Detail() string {
	if s == nil {
		return ""
	}
	parts := []string{
		fmt.Sprintf("来源=%s", s.RemoteAddr),
		fmt.Sprintf("Origin=%q", s.Origin),
		fmt.Sprintf("UA=%q", s.UserAgent),
		fmt.Sprintf("请求=%s %s", s.Method, s.Path),
		fmt.Sprintf("令牌=%s", s.TokenState),
	}
	if s.Count > 1 {
		parts = append(parts, fmt.Sprintf("合计=%d 次", s.Count))
	}
	return strings.Join(parts, " ")
}

// clientAddr 取请求方地址：优先连接对端，其次 X-Forwarded-For。
//
// 本服务只监听回环，正常情况连接对端就是 127.0.0.1:port；但要的是端口，
// 端口能区分「浏览器扩展」和「另一个本机程序」的同时在线连接。
func clientAddr(r *http.Request) string {
	if r == nil {
		return ""
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
		if i := strings.Index(fwd, ","); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return fwd
	}
	if host, port, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return net.JoinHostPort(host, port)
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "未知（无连接信息）"
}

// newAuthFailure 从请求构造一条失败摘要。
func newAuthFailure(r *http.Request, reason, tokenState string, now int64) *AuthFailureSummary {
	ua := ""
	origin := ""
	if r != nil {
		ua = strings.TrimSpace(r.UserAgent())
		if len(ua) > maxUserAgentLen {
			ua = ua[:maxUserAgentLen] + "…"
		}
		origin = r.Header.Get("Origin")
	}
	return &AuthFailureSummary{
		Count:      1,
		Reason:     reason,
		RemoteAddr: clientAddr(r),
		Origin:     origin,
		UserAgent:  ua,
		Method:     methodOf(r),
		Path:       pathOf(r),
		TokenState: tokenState,
		First:      now,
		Last:       now,
	}
}

func methodOf(r *http.Request) string {
	if r == nil {
		return ""
	}
	return r.Method
}

func pathOf(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.Path
}

// tokenStateFor 说明令牌处于什么状态，供告警与审计区分「没带」「带错了」。
func (s *LocalServer) tokenStateFor(r *http.Request) string {
	if r == nil {
		return "未知"
	}
	got := strings.TrimSpace(r.Header.Get("X-LocalPass-Token"))
	if got == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			got = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		}
	}
	if got == "" {
		return "缺失"
	}
	if s.TokenFunc != nil && strings.TrimSpace(s.TokenFunc()) == got {
		return "有效（来源被拒）"
	}
	return "不匹配"
}

// recordAuthFailure 记一次准入失败：合并计数，并在去抖窗口结束时回调一次告警。
func (s *LocalServer) recordAuthFailure(r *http.Request, reason string) {
	now := time.Now()
	fail := newAuthFailure(r, reason, s.tokenStateFor(r), now.UnixMilli())

	s.alertMu.Lock()
	if s.alertSum == nil {
		delay := s.alertDelay
		if delay <= 0 {
			delay = alertDebounce
		}
		s.alertSum = fail
		s.alertTimer = time.AfterFunc(delay, s.flushAlert)
	} else {
		s.alertSum.Count++
		s.alertSum.Last = fail.Last
		// 用最近一次的原因/来源覆盖，告警展示的是「最后一次长什么样」
		s.alertSum.Reason = fail.Reason
		s.alertSum.RemoteAddr = fail.RemoteAddr
		s.alertSum.Origin = fail.Origin
		s.alertSum.UserAgent = fail.UserAgent
		s.alertSum.Method = fail.Method
		s.alertSum.Path = fail.Path
		s.alertSum.TokenState = fail.TokenState
	}
	s.alertMu.Unlock()
}

// flushAlert 交付聚合结果。回调放在 goroutine 里：可能是前端事件、也可能是系统通知，
// 都不该占着锁或者在 HTTP 处理链上同步等。
func (s *LocalServer) flushAlert() {
	s.alertMu.Lock()
	sum := s.alertSum
	s.alertSum = nil
	s.alertTimer = nil
	s.alertMu.Unlock()

	if sum == nil {
		return
	}
	// 聚合本身也留一条审计：单条失败可能因为日志节流没记全，这条保证「有事发生过」有据可查。
	if s.AuditManager != nil {
		s.AuditManager.LogEvent("EXTENSION", "检测到未授权访问", sum.Path, "DENIED", sum.Detail())
	}
	if s.AlertFunc == nil {
		return
	}
	fn := s.AlertFunc
	go func() {
		defer func() { _ = recover() }() // 告警失败不能影响服务
		fn(*sum)
	}()
}

// stopAlerts 停止待交付的告警（服务停止时调用）。
func (s *LocalServer) stopAlerts() {
	s.alertMu.Lock()
	defer s.alertMu.Unlock()
	if s.alertTimer != nil {
		s.alertTimer.Stop()
		s.alertTimer = nil
	}
	s.alertSum = nil
}
