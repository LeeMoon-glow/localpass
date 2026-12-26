package core

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"
)

// DefaultAddr 本地服务的默认监听地址。浏览器扩展把该地址写死在
// browser-extension/background.js 里，改动需同步改扩展。
const DefaultAddr = "127.0.0.1:4848"

// LocalServer 给浏览器扩展用的本地 HTTP 服务。
//
// 生命周期：Start/Stop 幂等且并发安全（GUI 多次解锁、服务模式重启都会调用）。
// 端口被占用时返回错误而不是 panic —— 后台常驻场景下崩掉整个进程代价太高。
type LocalServer struct {
	mu        sync.Mutex
	server    *http.Server
	listener  net.Listener
	addr      string
	startedAt time.Time
	requests  atomic.Int64
	lastReqAt atomic.Int64 // UnixMilli，0 表示尚无请求

	// 最近一次接入的扩展版本。扩展每次请求都会带 X-LocalPass-Ext-Version，
	// 用来回答「我明明更新了插件，为什么还是旧行为」——可能是浏览器加载了另一份旧副本。
	clientMu   sync.Mutex
	clientVer  string
	clientSeen int64

	// Callbacks to interact with the main app state
	GetPasswordsFunc func() ([]PasswordItem, error)
	AddPasswordFunc  func(item PasswordItem) error
	// IsUnlockedFunc 可选，用于 /api/status 汇报解锁状态。
	IsUnlockedFunc func() bool
	// TokenFunc 返回扩展访问所需的令牌。为空时所有数据接口一律拒绝 ——
	// 「默认无鉴权」等于把密码库暴露给本机任意进程和任意网页。
	TokenFunc func() string

	AuditManager *AuditManager
	// Logf 可选日志出口，nil 时丢弃（服务模式会注入写文件的 logger）。
	Logf func(format string, args ...any)

	// AlertFunc 在出现准入失败时被回调一次（带聚合计数），由应用层决定如何提醒用户。
	// 回调在独立 goroutine 中执行，实现里不要长时间阻塞。
	AlertFunc func(summary AuthFailureSummary)

	alertMu    sync.Mutex
	alertSum   *AuthFailureSummary
	alertTimer *time.Timer

	// 加密通道的防重放缓存：已用过的请求 nonce。
	seenMu sync.Mutex
	seen   *Seen
	// alertDelay 覆盖告警去抖窗口（仅测试用；为零时取 alertDebounce）。
	alertDelay time.Duration
}

// LocalServerStats 本地服务运行快照，供 UI / --status 展示。
type LocalServerStats struct {
	Running       bool   `json:"running"`
	Addr          string `json:"addr"`
	Requests      int64  `json:"requests"`
	LastRequestAt int64  `json:"lastRequestAt"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

// ExtensionClientInfo 最近一次接入的浏览器扩展版本。
//
// Current 是桌面端自带的扩展版本（与 appVersion 同源），Outdated 为 true 说明
// 浏览器里跑的是旧副本：行为可能还是旧逻辑，用户再怎么试也复现不了新版修复。
type ExtensionClientInfo struct {
	Version  string `json:"version"`
	SeenAt   int64  `json:"seenAt"`
	Current  string `json:"current"`
	Outdated bool   `json:"outdated"`
}

// noteExtensionVersion 记录扩展上报的版本（每次请求都会带）。
func (s *LocalServer) noteExtensionVersion(v string) {
	if v == "" {
		return
	}
	s.clientMu.Lock()
	s.clientVer = v
	s.clientSeen = time.Now().UnixMilli()
	s.clientMu.Unlock()
}

// ExtensionClient 返回最近一次接入的扩展版本快照。
func (s *LocalServer) ExtensionClient(current string) ExtensionClientInfo {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	return ExtensionClientInfo{
		Version:  s.clientVer,
		SeenAt:   s.clientSeen,
		Current:  current,
		Outdated: s.clientVer != "" && current != "" && s.clientVer != current,
	}
}

func NewLocalServer(getPasswords func() ([]PasswordItem, error), addPassword func(item PasswordItem) error, auditMgr *AuditManager) *LocalServer {
	return &LocalServer{
		GetPasswordsFunc: getPasswords,
		AddPasswordFunc:  addPassword,
		AuditManager:     auditMgr,
	}
}

func (s *LocalServer) logf(format string, args ...any) {
	if s.Logf == nil {
		return
	}
	s.Logf(format, args...)
}

// Start 在 addr 上监听；addr 为空时使用 DefaultAddr。已在运行则直接返回 nil。
func (s *LocalServer) Start(addr string) error {
	if addr == "" {
		addr = DefaultAddr
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		return nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/passwords", s.handleGetPasswords)
	mux.HandleFunc("/api/save", s.handleSavePassword)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/webauthn/create", s.handleWebAuthnCreate)
	mux.HandleFunc("/api/webauthn/get", s.handleWebAuthnGet)
	mux.HandleFunc("/api/verify", s.handleVerify)

	// 先显式 Listen，拿到「端口被占用」这类错误，而不是在 goroutine 里 panic。
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("无法监听 %s（端口可能已被其它实例占用）: %w", addr, err)
	}

	srv := &http.Server{
		// 顺序：活跃度统计 → 来源/令牌准入 → 应用层解密/加密 → 路由
		Handler:           s.track(s.guard(s.secure(mux))),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second, // 空闲连接尽快回收，后台常驻不留长连接
		MaxHeaderBytes:    16 << 10,
	}

	s.server = srv
	s.listener = ln
	s.addr = ln.Addr().String()
	s.startedAt = time.Now()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.logf("[server] 服务异常退出: %v", err)
		}
	}()

	s.logf("[server] 本地服务已启动: http://%s", s.addr)
	return nil
}

func (s *LocalServer) Stop() {
	s.mu.Lock()
	srv := s.server
	s.server = nil
	s.listener = nil
	s.mu.Unlock()
	if srv == nil {
		return
	}
	s.stopAlerts()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	s.logf("[server] 本地服务已停止")
}

// Running 服务是否在监听。
func (s *LocalServer) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.server != nil
}

// Addr 返回实际监听地址（未运行时为最后一次的地址）。
func (s *LocalServer) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// Stats 返回运行快照。
func (s *LocalServer) Stats() LocalServerStats {
	s.mu.Lock()
	running := s.server != nil
	addr := s.addr
	started := s.startedAt
	s.mu.Unlock()

	st := LocalServerStats{
		Running:       running,
		Addr:          addr,
		Requests:      s.requests.Load(),
		LastRequestAt: s.lastReqAt.Load(),
	}
	if running && !started.IsZero() {
		st.UptimeSeconds = int64(time.Since(started).Seconds())
	}
	return st
}

// IdleSeconds 距最近一次请求的秒数；从未有请求时按启动时间算。
func (s *LocalServer) IdleSeconds() int64 {
	last := s.lastReqAt.Load()
	if last == 0 {
		s.mu.Lock()
		started := s.startedAt
		s.mu.Unlock()
		if started.IsZero() {
			return 0
		}
		return int64(time.Since(started).Seconds())
	}
	return int64(time.Since(time.UnixMilli(last)).Seconds())
}

// track 记录活跃度，供空闲锁定与内存回收判断。
func (s *LocalServer) track(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.lastReqAt.Store(time.Now().UnixMilli())
		// 密码响应绝不进任何缓存
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// extensionOriginPrefixes 允许的来源前缀：Chrome/Edge 为 chrome-extension://，Firefox 为 moz-extension://。
var extensionOriginPrefixes = []string{"chrome-extension://", "moz-extension://"}

func isExtensionOrigin(origin string) bool {
	for _, p := range extensionOriginPrefixes {
		if strings.HasPrefix(origin, p) {
			return true
		}
	}
	return false
}

// lastDenyLog 被拒请求的日志节流时间戳（UnixMilli）。
var lastDenyLog atomic.Int64

// guard 本地服务的准入检查：来源 + 令牌。
//
// 威胁模型（攻击面全在 127.0.0.1 上）：
//  1. 任意网页：浏览器允许页面访问回环地址时，若 CORS 放开，页面就能读走凭据；
//  2. 伪装成扩展的第三方页面：Origin 不是 chrome-extension://，这里直接 403；
//  3. 本机其它进程 / 恶意扩展：拿不到令牌，401。
//
// 所以：带 Origin 的请求必须是扩展来源；除 /api/status 外都必须带正确令牌。
// 不再返回 Access-Control-Allow-Origin: *，只对扩展来源回显。
func (s *LocalServer) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		if r.Method == http.MethodOptions {
			if !isExtensionOrigin(origin) {
				// 预检被拒同样要留痕：正常页面不会对本机端口发预检，这基本就是网页在试探。
				s.deny(w, r, "非扩展来源（预检）: "+origin, http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers",
				"Content-Type, X-LocalPass-Token, X-LocalPass-Ext-Version, X-LP-Enc, X-LP-Nonce, X-LP-Ts")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if origin != "" && !isExtensionOrigin(origin) {
			s.deny(w, r, "非扩展来源: "+origin, http.StatusForbidden)
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}

		// /api/status 只回报运行状态，放行让扩展判断「桌面端是否在跑」；其余接口必须带令牌。
		if r.URL.Path != "/api/status" && !s.tokenOK(r) {
			s.deny(w, r, "令牌无效", http.StatusUnauthorized)
			return
		}

		// 只有通过准入的请求才采信版本号，避免任意页面伪造
		s.noteExtensionVersion(strings.TrimSpace(r.Header.Get("X-LocalPass-Ext-Version")))

		next.ServeHTTP(w, r)
	})
}

// tokenOK 校验请求携带的令牌（头或 Bearer），常量时间比较避免被计时侧信道试探。
func (s *LocalServer) tokenOK(r *http.Request) bool {
	want := ""
	if s.TokenFunc != nil {
		want = strings.TrimSpace(s.TokenFunc())
	}
	if want == "" {
		return false // 未配置令牌时一律拒绝，绝不退化成「无鉴权」
	}
	got := strings.TrimSpace(r.Header.Get("X-LocalPass-Token"))
	if got == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			got = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		}
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// deny 记录并拒绝请求。
//
// 被拒请求可能被恶意页面高频刷，写盘与打屏按秒节流；但每一次都会进入告警聚合，
// 所以「有失败发生过」不会被节流吞掉（聚合结果由 flushAlert 交付并落审计）。
// 留痕内容包含来源地址与端口、Origin、UA、方法与路径、令牌状态 —— 事后要能回答
// 「是谁在什么时候试了什么」，只有一条 "denied" 是没用的。
func (s *LocalServer) deny(w http.ResponseWriter, r *http.Request, reason string, code int) {
	s.recordAuthFailure(r, reason)

	now := time.Now().UnixMilli()
	if last := lastDenyLog.Load(); now-last > 1000 && lastDenyLog.CompareAndSwap(last, now) {
		detail := newAuthFailure(r, reason, s.tokenStateFor(r), now)
		s.logf("[server] 拒绝请求：%s", detail.Detail())
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("EXTENSION", "请求被拒绝", detail.Path, "DENIED", detail.Detail())
		}
	}
	http.Error(w, "denied", code)
}

func (s *LocalServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := s.Stats()
	unlocked := false
	if s.IsUnlockedFunc != nil {
		unlocked = s.IsUnlockedFunc()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"ok":            true,
		"service":       "localpass",
		"unlocked":      unlocked,
		"addr":          st.Addr,
		"uptimeSeconds": st.UptimeSeconds,
		"requests":      st.Requests,
	})
}

func (s *LocalServer) handleGetPasswords(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	domain := strings.TrimSpace(r.URL.Query().Get("domain"))
	// 必须带站点名：不带参数就返回整库的话，任何能连到本机端口的程序/网页
	// 都能一次拿走全部密码。扩展的三处调用都带 domain，不受影响。
	if domain == "" {
		http.Error(w, "缺少 domain 参数：只支持按站点查询", http.StatusBadRequest)
		return
	}

	passwords, err := s.GetPasswordsFunc()
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	var matched []PasswordItem
	for _, p := range passwords {
		if p.URL != "" && hostMatches(domain, p.URL) {
			matched = append(matched, p)
		}
	}

	// Always return an array
	if matched == nil {
		matched = []PasswordItem{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(matched)

	if s.AuditManager != nil && domain != "" {
		s.AuditManager.LogEvent("EXTENSION", "Fetch Passwords", domain, "SUCCESS", "")
	}
}

// isPublicSuffix 基于 Mozilla PSL（含 ICANN 与私有段）判断 host 是否为公共后缀。
//
// 公共后缀（com / co.uk / github.io / pages.dev / s3.amazonaws.com 等）不是可用的
// 站点标识：?domain=github.io 一旦放行，就能一次列出该后缀下所有托管站点的凭据。
// 改用 golang.org/x/net/publicsuffix 内嵌的完整 PSL，不再依赖手写黑名单。
func isPublicSuffix(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" || !strings.Contains(host, ".") {
		return true
	}
	ps, _ := publicsuffix.PublicSuffix(host)
	return ps == host
}

// hostMatches 判断页面域名与条目网址是否属于同一可注册域（eTLD+1）内的同站主机。
//
// 边界：
//  1. 双方必须同属一个可注册域，杜绝 github.io / co.uk 等公共后缀下兄弟站点互串；
//  2. 公共后缀本身一律不能作为查询条件或条目主机；
//  3. 只做域名边界匹配（"." 分隔），不接受子串包含，防钓鱼站仿冒；
//  4. IP 字面量只做精确匹配，不做父子域推导。
func hostMatches(pageHost, rawURL string) bool {
	d := strings.ToLower(strings.TrimSuffix(NormalizeHost(pageHost), "."))
	h := strings.ToLower(strings.TrimSuffix(NormalizeHost(rawURL), "."))
	if d == "" || h == "" || strings.ContainsAny(d+h, " :/@\\?#") {
		return false
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return d == h
	}
	if isPublicSuffix(d) || isPublicSuffix(h) {
		return false
	}
	siteD, errD := publicsuffix.EffectiveTLDPlusOne(d)
	siteH, errH := publicsuffix.EffectiveTLDPlusOne(h)
	if errD != nil || errH != nil || siteD != siteH {
		return false
	}
	return h == d || strings.HasSuffix(h, "."+d) || strings.HasSuffix(d, "."+h)
}

func (s *LocalServer) handleSavePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req PasswordItem
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	if err := s.AddPasswordFunc(req); err != nil {
		// 失败也要留痕：扩展把「没写进库」当成功的话，这里就是唯一的现场记录
		if s.AuditManager != nil {
			target := req.Username + "@" + req.URL
			s.AuditManager.LogEvent("VAULT", "Save Password", target, "FAILED", err.Error())
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})

	if s.AuditManager != nil {
		target := req.Username + "@" + req.URL
		s.AuditManager.LogEvent("VAULT", "Save Password", target, "SUCCESS", "")
	}
}

func (s *LocalServer) handleWebAuthnCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req WebAuthnCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.RPID = normalizeWebAuthnRPID(req.RPID)
	req.Origin = strings.TrimSpace(req.Origin)
	if err := validateWebAuthnOrigin(req.RPID, req.Origin, req.Challenge); err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Create", req.RPID, "FAILED", err.Error())
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.logf("[WebAuthn] Create req: rpId=%s rpName=%s user=%s", req.RPID, req.RPName, req.UserName)

	resp, err := GenerateWebAuthnCreateResponse(req)
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Create", req.RPID, "FAILED", err.Error())
		}
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	// Create a new password item to hold the passkey
	item := PasswordItem{
		ID:       resp.ID, // Use credential ID as item ID for easy lookup
		Type:     "passkey",
		Title:    req.RPName + " (Passkey)",
		Username: req.UserName,
		URL:      "https://" + req.RPID,
		Passkey:  &resp.Passkey,
	}

	err = s.AddPasswordFunc(item)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
	s.logf("[WebAuthn] Create success: credentialId=%s rpId=%s", resp.ID, req.RPID)

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Passkey Create", req.RPID, "SUCCESS", "")
	}
}

func (s *LocalServer) handleWebAuthnGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req WebAuthnGetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.RPID = normalizeWebAuthnRPID(req.RPID)
	req.Origin = strings.TrimSpace(req.Origin)
	if err := validateWebAuthnOrigin(req.RPID, req.Origin, req.Challenge); err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "FAILED", err.Error())
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// 通行密钥签名是不可逆的敏感操作：必须在生物识别/主密码验证后短时间内执行。
	if !s.validVerifyProof(req.VerifyProof) {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "FAILED", "缺少有效二次验证凭证")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "需要二次验证后才能使用通行密钥签名"})
		return
	}

	passwords, err := s.GetPasswordsFunc()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]string{"error": "Failed to get passwords"})
		return
	}

	// Find a passkey for this RP
	var targetPasskey *PasskeyData
	for _, p := range passwords {
		if p.Passkey != nil && normalizeWebAuthnRPID(p.Passkey.RPID) == req.RPID {
			// If CredentialID is provided, match exactly
			if req.CredentialID != "" {
				if p.Passkey.CredentialID == req.CredentialID {
					targetPasskey = p.Passkey
					break
				}
			} else {
				// Fallback to first one if no CredentialID provided
				targetPasskey = p.Passkey
				break
			}
		}
	}

	if targetPasskey == nil {
		json.NewEncoder(w).Encode(map[string]string{"error": "No passkey found for this website"})
		return
	}

	resp, err := GenerateWebAuthnGetResponse(req, targetPasskey)
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "FAILED", err.Error())
		}
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Passkey Sign-in", req.RPID, "SUCCESS", "")
	}
}

func (s *LocalServer) handleVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	err := AuthenticateBiometric("验证以在网页中填充密码")
	if err != nil {
		if s.AuditManager != nil {
			s.AuditManager.LogEvent("AUTH", "Biometric Verify", "Autofill", "FAILED", err.Error())
		}
		http.Error(w, "Verification failed", http.StatusUnauthorized)
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"proof":   s.issueVerifyProof(),
	})

	if s.AuditManager != nil {
		s.AuditManager.LogEvent("AUTH", "Biometric Verify", "Autofill", "SUCCESS", "")
	}
}
