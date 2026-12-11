package core

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 跨语言测试向量：这几个常量必须和 browser-extension/test/chan_test.mjs 里的完全一致。
// 只要有一侧改了 HKDF 参数、info 字符串、base64url 变体或 GCM 用法，这里立刻失败。
const (
	vecToken   = "test-token"
	vecReqCT   = "MfVatQidizypYk1cMpb4I1KXpaZt"
	vecRootKey = "_QoMdjYIPWwmr8ypvRPr0HlbPej7ZYHQBJE-7la49tk"
)

func vecNonce() []byte {
	n := make([]byte, 12)
	for i := range n {
		n[i] = byte(i)
	}
	return n
}

func TestChannelMatchesJSTestVector(t *testing.T) {
	ch, err := NewChannel(vecToken)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.RawURLEncoding.EncodeToString(ch.root); got != vecRootKey {
		t.Fatalf("根密钥与扩展侧不一致\n got=%s\nwant=%s", got, vecRootKey)
	}

	aead, err := ch.requestKey(vecNonce())
	if err != nil {
		t.Fatal(err)
	}
	ct := aead.Seal(nil, vecNonce(), []byte("hello"), nil)
	if got := base64.RawURLEncoding.EncodeToString(ct); got != vecReqCT {
		t.Fatalf("请求密文与扩展侧不一致\n got=%s\nwant=%s", got, vecReqCT)
	}
}

// 令牌不匹配（或数据被改）时必须解不开，且不能返回半截明文。
func TestChannelRejectsWrongTokenAndTampering(t *testing.T) {
	good, err := NewChannel(vecToken)
	if err != nil {
		t.Fatal(err)
	}
	aead, _ := good.requestKey(vecNonce())
	ct := aead.Seal(nil, vecNonce(), []byte(`{"a":1}`), nil)

	if _, err := good.OpenRequest(vecNonce(), ct); err != nil {
		t.Fatalf("正确令牌应能解开: %v", err)
	}

	bad, _ := NewChannel("other-token")
	if _, err := bad.OpenRequest(vecNonce(), ct); err == nil {
		t.Fatal("错误令牌不应解开")
	}

	tampered := append([]byte(nil), ct...)
	tampered[0] ^= 0xff
	if _, err := good.OpenRequest(vecNonce(), tampered); err == nil {
		t.Fatal("被篡改的密文不应解开")
	}
}

// 时间戳超出窗口即拒绝：拦住把旧请求原样重放的攻击。
func TestEncryptedRequestRejectsStaleTimestamp(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return vecToken }}
	// 直接走中间件，测的是 openEncrypted 的拒绝路径
	h := s.secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("不应放行") }))
	req := encryptedRequest(t, s, "GET", "/api/passwords", nil, time.Now().Add(-10*time.Minute))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("过期时间戳应 400，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "时间戳") {
		t.Fatalf("错误信息应说明时间戳问题：%s", rec.Body.String())
	}
}

// 同一个请求原样发两次，第二次必须被当作重放拒绝。
func TestEncryptedRequestRejectsReplay(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return vecToken }}
	var hits int
	h := s.secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	}))

	// 重放 = 把同一个请求原样再发一次（同 nonce、同密文）
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	req := encryptedRequestNonce(t, s, "GET", "/api/passwords", nil, time.Now(), nonce)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || hits != 1 {
		t.Fatalf("首次请求应放行，实际 %d（hits=%d）", rec.Code, hits)
	}

	again := encryptedRequestNonce(t, s, "GET", "/api/passwords", nil, time.Now(), nonce)
	againRec := httptest.NewRecorder()
	h.ServeHTTP(againRec, again)
	if againRec.Code != http.StatusBadRequest {
		t.Fatalf("重放应 400，实际 %d", againRec.Code)
	}
	if !strings.Contains(againRec.Body.String(), "重放") {
		t.Fatalf("错误信息应说明重放：%s", againRec.Body.String())
	}
}

// 老扩展不带 X-LP-Enc：返回 426，让用户知道要更新扩展，而不是笼统的失败。
func TestPlaintextClientGetsUpgradeRequired(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return vecToken }}
	h := s.secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("不应放行明文请求") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/passwords?domain=a.com", nil))
	if rec.Code != http.StatusUpgradeRequired {
		t.Fatalf("明文请求应 426，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "更新浏览器扩展") {
		t.Fatalf("提示应引导更新扩展：%s", rec.Body.String())
	}
}

// 响应必须加密：明文响应等于白做，抓包直接看到密码。
func TestResponseIsEncryptedAndDecryptable(t *testing.T) {
	s := &LocalServer{
		TokenFunc: func() string { return vecToken },
		GetPasswordsFunc: func() ([]PasswordItem, error) {
			return []PasswordItem{{ID: "1", URL: "https://a.com", Password: "super-secret"}}, nil
		},
	}
	h := s.secure(http.HandlerFunc(s.handleGetPasswords))
	req := encryptedRequest(t, s, "GET", "/api/passwords?domain=a.com", nil, time.Now())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret") {
		t.Fatal("响应体里出现了明文密码")
	}
	if rec.Header().Get("X-LP-Enc") != chanVersion {
		t.Fatal("响应缺少 X-LP-Enc 头")
	}

	ch, _ := NewChannel(vecToken)
	nonce := mustB64(t, req.Header.Get("X-LP-Nonce"))
	resNonce := mustB64(t, rec.Header().Get("X-LP-Nonce"))
	sealed := mustB64(t, rec.Body.String())
	aead, err := ch.responseKey(nonce)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := aead.Open(nil, resNonce, sealed, nil)
	if err != nil {
		t.Fatalf("响应解密失败: %v", err)
	}
	if !strings.Contains(string(plain), "super-secret") {
		t.Fatalf("解密后的响应不对: %s", plain)
	}
}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("base64 解码失败: %v", err)
	}
	return b
}

// encryptedRequest 构造一个符合协议的请求（测试专用客户端）。
func encryptedRequest(t *testing.T, s *LocalServer, method, path string, body []byte, ts time.Time) *http.Request {
	t.Helper()
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return encryptedRequestNonce(t, s, method, path, body, ts, nonce)
}

// encryptedRequestNonce 用指定 nonce 构造请求，便于重放测试。
func encryptedRequestNonce(t *testing.T, s *LocalServer, method, path string, body []byte, ts time.Time, nonce []byte) *http.Request {
	t.Helper()
	ch, err := NewChannel(s.token())
	if err != nil {
		t.Fatalf("构造通道失败: %v", err)
	}
	aead, err := ch.requestKey(nonce)
	if err != nil {
		t.Fatal(err)
	}
	sealed := aead.Seal(nil, nonce, body, nil)

	req := httptest.NewRequest(method, path, strings.NewReader(base64.RawURLEncoding.EncodeToString(sealed)))
	req.Header.Set("X-LP-Enc", chanVersion)
	req.Header.Set("X-LP-Nonce", base64.RawURLEncoding.EncodeToString(nonce))
	req.Header.Set("X-LP-Ts", strconv.FormatInt(ts.Unix(), 10))
	req.Header.Set("X-LocalPass-Token", s.token())
	req.Header.Set("Content-Type", "application/octet-stream")
	return req
}
