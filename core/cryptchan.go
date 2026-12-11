package core

// 扩展 ↔ 本地服务的应用层加密通道。
//
// 为什么不用 TLS：浏览器不会信任回环地址上的自签证书，扩展也没法给 fetch 装自定义
// CA，`https://127.0.0.1` 只会换来证书错误。所以走「预共享令牌派生密钥 + AES-GCM」：
// 抓包工具只能看到密文，拿不到令牌也派生不出密钥。
//
// 协议（v1）：
//   请求头  X-LP-Enc: v1
//          X-LP-Nonce: base64url(12 字节随机)
//          X-LP-Ts:    unix 秒
//   请求体  base64url(AES-256-GCM(K_req, nonce=reqNonce, 明文))
//   响应头  X-LP-Enc: v1 · X-LP-Nonce: base64url(resNonce)
//   响应体  base64url(AES-256-GCM(K_res, nonce=resNonce, 明文))
//
// 密钥派生（与 background.js 一一对应，改动需两侧同步）：
//   K     = HKDF-SHA256(ikm=令牌, salt=空, info="localpass-ext-v1", 32 字节)
//   K_req = HKDF-SHA256(ikm=K,   salt=reqNonce, info="lp-req", 32 字节)
//   K_res = HKDF-SHA256(ikm=K,   salt=reqNonce, info="lp-res", 32 字节)
//
// 每个请求都用新的随机 nonce 派生一次性密钥，因此不存在 nonce 复用问题；
// 重放靠「时间戳窗口 + 已见 nonce 缓存」拦，两者都在服务端做。

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/hkdf"
)

const (
	// ChanInfo 是密钥派生的域分隔字符串，与扩展保持一致。
	ChanInfo      = "localpass-ext-v1"
	chanReqInfo   = "lp-req"
	chanResInfo   = "lp-res"
	chanNonceLen  = 12
	chanVersion   = "v1"
	chanTsWindow  = 120 * time.Second
	chanSeenLimit = 8192
)

// Channel 以配对令牌为根，派生出收发密钥。
type Channel struct {
	root []byte
}

// NewChannel 由令牌派生根密钥；令牌为空时拒绝构造（无密钥可用）。
func NewChannel(token string) (*Channel, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("未配置扩展令牌，无法建立加密通道")
	}
	k, err := deriveKey([]byte(token), nil, ChanInfo)
	if err != nil {
		return nil, err
	}
	return &Channel{root: k}, nil
}

func deriveKey(ikm, salt []byte, info string) ([]byte, error) {
	r := hkdf.New(sha256.New, ikm, salt, []byte(info))
	out := make([]byte, 32)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, err
	}
	return out, nil
}

func gcmFor(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// RequestKey / ResponseKey 分别派生本次请求与响应用的 AES-GCM。
func (c *Channel) requestKey(nonce []byte) (cipher.AEAD, error) {
	k, err := deriveKey(c.root, nonce, chanReqInfo)
	if err != nil {
		return nil, err
	}
	return gcmFor(k)
}

func (c *Channel) responseKey(nonce []byte) (cipher.AEAD, error) {
	k, err := deriveKey(c.root, nonce, chanResInfo)
	if err != nil {
		return nil, err
	}
	return gcmFor(k)
}

// OpenRequest 解出请求明文，返回明文、请求 nonce 与错误。
func (c *Channel) OpenRequest(nonce, body []byte) ([]byte, error) {
	if len(nonce) != chanNonceLen {
		return nil, fmt.Errorf("nonce 长度应为 %d，实际 %d", chanNonceLen, len(nonce))
	}
	aead, err := c.requestKey(nonce)
	if err != nil {
		return nil, err
	}
	if len(body) < aead.Overhead() {
		return nil, errors.New("密文长度不足")
	}
	plain, err := aead.Open(nil, nonce, body, nil)
	if err != nil {
		return nil, errors.New("请求解密失败（令牌不匹配或数据被篡改）")
	}
	return plain, nil
}

// SealRequest 是客户端侧的加密（测试与自带诊断工具用），与 OpenRequest 对称。
func (c *Channel) SealRequest(nonce, plain []byte) ([]byte, error) {
	if len(nonce) != chanNonceLen {
		return nil, fmt.Errorf("nonce 长度应为 %d，实际 %d", chanNonceLen, len(nonce))
	}
	aead, err := c.requestKey(nonce)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nonce, plain, nil), nil
}

// OpenResponse 是客户端侧的解密，与 SealResponse 对称。
func (c *Channel) OpenResponse(reqNonce, resNonce, body []byte) ([]byte, error) {
	aead, err := c.responseKey(reqNonce)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, resNonce, body, nil)
}

// SealResponse 用本次请求的 nonce 派生响应密钥，并生成响应 nonce。
func (c *Channel) SealResponse(reqNonce, plain []byte) (resNonce, body []byte, err error) {
	aead, err := c.responseKey(reqNonce)
	if err != nil {
		return nil, nil, err
	}
	resNonce = make([]byte, chanNonceLen)
	if _, err := rand.Read(resNonce); err != nil {
		return nil, nil, err
	}
	return resNonce, aead.Seal(nil, resNonce, plain, nil), nil
}

// Seen 记录已用过的请求 nonce，拦重放。
type Seen struct {
	mu  sync.Mutex
	ids map[string]int64 // nonce → 首次出现时间（Unix 秒）
}

func newSeen() *Seen { return &Seen{ids: make(map[string]int64)} }

// CheckAndMark 返回 false 表示这个 nonce 已经用过（重放）。
func (s *Seen) CheckAndMark(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.ids[id]; ok {
		return false
	}
	if len(s.ids) >= chanSeenLimit {
		// 超过上限就清掉过期记录；即使清不干净也不能让内存无界增长
		cut := now.Add(-2 * chanTsWindow).Unix()
		for k, at := range s.ids {
			if at < cut {
				delete(s.ids, k)
			}
		}
		if len(s.ids) >= chanSeenLimit {
			s.ids = make(map[string]int64)
		}
	}
	s.ids[id] = now.Unix()
	return true
}

// ---------------------------------------------------------------------------
// HTTP 侧：请求解密 + 响应加密
// ---------------------------------------------------------------------------

var b64 = base64.RawURLEncoding

// encError 是「还没解密成功就失败」时返回的明文错误，带固定前缀，
// 扩展据此把问题归到「通道建立失败」而不是「业务失败」。
type encError struct{ msg string }

func (e *encError) Error() string { return "bad-enc: " + e.msg }

func encErrf(format string, args ...any) error {
	return &encError{msg: fmt.Sprintf(format, args...)}
}

// openEncrypted 校验并解开请求，返回明文与请求 nonce。
func (s *LocalServer) openEncrypted(r *http.Request) ([]byte, []byte, error) {
	if v := r.Header.Get("X-LP-Enc"); v != chanVersion {
		if v == "" {
			return nil, nil, encErrf("客户端未启用加密通道（X-LP-Enc 缺失），请更新浏览器扩展")
		}
		return nil, nil, encErrf("不支持的通道版本 %q", v)
	}

	tsRaw := r.Header.Get("X-LP-Ts")
	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return nil, nil, encErrf("时间戳缺失或格式错误")
	}
	now := time.Now()
	skew := now.Sub(time.Unix(ts, 0))
	if skew > chanTsWindow || skew < -chanTsWindow {
		return nil, nil, encErrf("时间戳超出允许范围（本机时钟偏差过大？）")
	}

	nonce, err := b64.DecodeString(r.Header.Get("X-LP-Nonce"))
	if err != nil || len(nonce) != chanNonceLen {
		return nil, nil, encErrf("nonce 缺失或长度不对")
	}

	ch, err := NewChannel(s.token())
	if err != nil {
		return nil, nil, encErrf("%v", err)
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, nil, encErrf("读取请求体失败")
	}

	// GET/HEAD 不能带 body（fetch 直接禁止），这类请求本来也没有明文要保护；
	// 响应仍然加密，且 nonce + 时间戳照样过防重放检查。
	var plain []byte
	if len(body) > 0 {
		sealed, err := b64.DecodeString(string(body))
		if err != nil {
			return nil, nil, encErrf("请求体不是合法的 base64url")
		}
		plain, err = ch.OpenRequest(nonce, sealed)
		if err != nil {
			return nil, nil, encErrf("%v", err)
		}
	}

	// 解密成功后才登记 nonce：伪造的请求不该污染重放缓存
	if !s.seenNonce(b64.EncodeToString(nonce), now) {
		return nil, nil, encErrf("检测到重放的请求（nonce 已使用）")
	}
	return plain, nonce, nil
}

func (s *LocalServer) seenNonce(id string, now time.Time) bool {
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	if s.seen == nil {
		s.seen = newSeen()
	}
	return s.seen.CheckAndMark(id, now)
}

// sealWriter 缓存 handler 的输出，最后整体加密写出。
//
// 为什么不逐段加密：响应都很小（JSON 数组/一个对象），缓冲更简单，
// 也避免分段加密把 Content-Length 弄错。
type sealWriter struct {
	header http.Header
	w      http.ResponseWriter
	ch     *Channel
	reqNon []byte
	status int
	buf    []byte
	wrote  bool
}

func newSealWriter(w http.ResponseWriter, ch *Channel, reqNonce []byte) *sealWriter {
	return &sealWriter{header: w.Header(), w: w, ch: ch, reqNon: reqNonce, status: http.StatusOK}
}

func (s *sealWriter) Header() http.Header { return s.header }

func (s *sealWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
}

func (s *sealWriter) Write(p []byte) (int, error) {
	if !s.wrote {
		s.wrote = true
	}
	s.buf = append(s.buf, p...)
	return len(p), nil
}

// finish 加密所有已写内容并真正发出响应。
func (s *sealWriter) finish() {
	resNonce, sealed, err := s.ch.SealResponse(s.reqNon, s.buf)
	if err != nil {
		s.header.Del("Content-Length")
		s.w.WriteHeader(http.StatusInternalServerError)
		_, _ = s.w.Write([]byte("seal-failed"))
		return
	}
	out := b64.EncodeToString(sealed)
	s.header.Set("X-LP-Enc", chanVersion)
	s.header.Set("X-LP-Nonce", b64.EncodeToString(resNonce))
	s.header.Set("Content-Type", "text/plain; charset=utf-8")
	s.header.Set("Content-Length", strconv.Itoa(len(out)))
	s.w.WriteHeader(s.status)
	_, _ = s.w.Write([]byte(out))
}

// secure 是加密通道中间件：解密请求、加密响应。
//
// 预检与 /api/status 不加密：前者没有响应体，后者只报运行状态、不含凭据，
// 但要给扩展弹窗留一个不需要密钥就能问「桌面端在跑吗」的探针。
func (s *LocalServer) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/api/status" {
			next.ServeHTTP(w, r)
			return
		}

		plain, nonce, err := s.openEncrypted(r)
		if err != nil {
			// 老扩展的版本号也要记下来：界面能据此提示「浏览器里那份扩展该更新了」，
			// 而不是让用户对着 426 干瞪眼。
			s.noteExtensionVersion(strings.TrimSpace(r.Header.Get("X-LocalPass-Ext-Version")))
			// 明文错误 + 426/400：扩展能据此提示「请更新扩展」或「通道建立失败」
			code := http.StatusBadRequest
			if v := r.Header.Get("X-LP-Enc"); v == "" {
				code = http.StatusUpgradeRequired
			}
			s.logf("[server] 加密通道拒绝 %s %s：%v", r.Method, r.URL.Path, err)
			if s.AuditManager != nil {
				s.AuditManager.LogEvent("EXTENSION", "加密通道拒绝", r.URL.Path, "FAILED",
					clientAddr(r)+" "+err.Error())
			}
			http.Error(w, err.Error(), code)
			return
		}

		ch, err := NewChannel(s.token())
		if err != nil {
			http.Error(w, "bad-enc: "+err.Error(), http.StatusUnauthorized)
			return
		}

		r.Body = io.NopCloser(strings.NewReader(string(plain)))
		r.ContentLength = int64(len(plain))
		sw := newSealWriter(w, ch, nonce)
		next.ServeHTTP(sw, r)
		sw.finish()
	})
}

// token 便捷取当前令牌。
func (s *LocalServer) token() string {
	if s.TokenFunc == nil {
		return ""
	}
	return s.TokenFunc()
}
