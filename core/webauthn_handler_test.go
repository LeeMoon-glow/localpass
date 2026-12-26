package core

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testChallenge = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"

func TestValidateWebAuthnOrigin(t *testing.T) {
	cases := []struct {
		name      string
		rpID      string
		origin    string
		challenge string
		wantOK    bool
	}{
		{"exact https", "example.com", "https://example.com", testChallenge, true},
		{"subdomain origin", "example.com", "https://login.example.com", testChallenge, true},
		{"with port", "example.com", "https://example.com:8443", testChallenge, true},
		{"localhost http", "localhost", "http://localhost:5173", testChallenge, true},
		{"public suffix rpId", "github.io", "https://github.io", testChallenge, false},
		{"private public suffix rpId", "pages.dev", "https://x.pages.dev", testChallenge, false},
		{"registrable domain under public suffix", "alice.github.io", "https://alice.github.io", testChallenge, true},
		{"sibling under public suffix", "alice.github.io", "https://bob.github.io", testChallenge, false},
		{"foreign origin", "example.com", "https://evil.test", testChallenge, false},
		{"suffix lookalike", "example.com", "https://example.com.evil.test", testChallenge, false},
		{"http non-localhost", "example.com", "http://example.com", testChallenge, false},
		{"userinfo in origin", "example.com", "https://user@example.com", testChallenge, false},
		{"path in origin", "example.com", "https://example.com/login", testChallenge, false},
		{"query in origin", "example.com", "https://example.com?x=1", testChallenge, false},
		{"fragment in origin", "example.com", "https://example.com#x", testChallenge, false},
		{"wildcard rpId", "*.example.com", "https://a.example.com", testChallenge, false},
		{"bad challenge chars", "example.com", "https://example.com", `abc"def`, false},
		{"empty challenge", "example.com", "https://example.com", "", false},
		{"oversized challenge", "example.com", "https://example.com", strings.Repeat("A", 600), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateWebAuthnOrigin(c.rpID, c.origin, c.challenge)
			if (err == nil) != c.wantOK {
				t.Fatalf("validateWebAuthnOrigin(%q, %q) = %v, wantOK=%v", c.rpID, c.origin, err, c.wantOK)
			}
		})
	}
}

// clientDataJSON 必须使用 JSON 编码，不可信字段中的引号/反斜杠不得破坏结构或注入字段。
func TestMarshalWebAuthnClientDataEscapes(t *testing.T) {
	tricky := `a"b\c` + "\n" + `,"crossOrigin":true,"inject":"`
	raw, err := marshalWebAuthnClientData("webauthn.create", tricky, tricky)
	if err != nil {
		t.Fatal(err)
	}
	var got webAuthnClientData
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("生成的 clientDataJSON 不是合法 JSON: %v (%s)", err, raw)
	}
	if got.Challenge != tricky || got.Origin != tricky || got.Type != "webauthn.create" || got.CrossOrigin {
		t.Fatalf("转义后字段被篡改: %+v", got)
	}
	if strings.Contains(string(raw), `"inject":"`) {
		t.Fatalf("出现字段注入: %s", raw)
	}
}

func TestGenerateWebAuthnCreateResponseValidatesOrigin(t *testing.T) {
	valid := WebAuthnCreateRequest{
		RPID: "example.com", Origin: "https://login.example.com",
		Challenge: testChallenge, RPName: "Example", UserName: "alice",
	}
	resp, err := GenerateWebAuthnCreateResponse(valid)
	if err != nil {
		t.Fatalf("合法请求应成功: %v", err)
	}
	clientData, err := base64.RawURLEncoding.DecodeString(resp.Response.ClientDataJSON)
	if err != nil {
		t.Fatal(err)
	}
	var cd webAuthnClientData
	if err := json.Unmarshal(clientData, &cd); err != nil {
		t.Fatal(err)
	}
	if cd.Type != "webauthn.create" || cd.Challenge != valid.Challenge || cd.Origin != valid.Origin || cd.CrossOrigin {
		t.Fatalf("clientDataJSON 内容不对: %+v", cd)
	}
	if resp.Passkey.RPID != "example.com" {
		t.Fatalf("passkey rpId 未规范化: %q", resp.Passkey.RPID)
	}

	bad := valid
	bad.Origin = "https://evil.test"
	if _, err := GenerateWebAuthnCreateResponse(bad); err == nil {
		t.Fatal("origin 与 rpId 不匹配时必须拒绝")
	}
}

func TestGenerateWebAuthnGetResponseBindsOriginAndPasskey(t *testing.T) {
	created, err := GenerateWebAuthnCreateResponse(WebAuthnCreateRequest{
		RPID: "example.com", Origin: "https://example.com",
		Challenge: testChallenge, UserName: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := WebAuthnGetRequest{
		RPID: "example.com", Origin: "https://login.example.com",
		Challenge: testChallenge, CredentialID: created.ID,
	}
	resp, err := GenerateWebAuthnGetResponse(valid, &created.Passkey)
	if err != nil {
		t.Fatalf("合法请求应成功: %v", err)
	}
	clientData, err := base64.RawURLEncoding.DecodeString(resp.Response.ClientDataJSON)
	if err != nil {
		t.Fatal(err)
	}
	var cd webAuthnClientData
	if err := json.Unmarshal(clientData, &cd); err != nil {
		t.Fatal(err)
	}
	if cd.Type != "webauthn.get" || cd.Challenge != valid.Challenge || cd.Origin != valid.Origin || cd.CrossOrigin {
		t.Fatalf("clientDataJSON 内容不对: %+v", cd)
	}

	authData, err := base64.RawURLEncoding.DecodeString(resp.Response.AuthenticatorData)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(resp.Response.Signature)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(created.Passkey.PrivateKey))
	priv, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	cdHash := sha256.Sum256(clientData)
	signed := sha256.Sum256(append(authData, cdHash[:]...))
	if !ecdsa.VerifyASN1(priv.(*ecdsa.PrivateKey).Public().(*ecdsa.PublicKey), signed[:], sig) {
		t.Fatal("断言签名校验失败")
	}

	badOrigin := valid
	badOrigin.Origin = "https://evil.test"
	if _, err := GenerateWebAuthnGetResponse(badOrigin, &created.Passkey); err == nil {
		t.Fatal("伪造 origin 必须拒绝")
	}
	other := created.Passkey
	other.RPID = "other.example"
	if _, err := GenerateWebAuthnGetResponse(valid, &other); err == nil {
		t.Fatal("passkey 与 rpId 不匹配必须拒绝")
	}
}

func TestVerifyProof(t *testing.T) {
	s := &LocalServer{TokenFunc: func() string { return "pair-token-123" }}
	proof := s.issueVerifyProof()
	if proof == "" || !s.validVerifyProof(proof) {
		t.Fatal("有效凭证应通过校验")
	}
	if s.validVerifyProof(proof+"x") || s.validVerifyProof("") || s.validVerifyProof("not-a-proof") {
		t.Fatal("篡改或空凭证必须拒绝")
	}

	other := &LocalServer{TokenFunc: func() string { return "different-token" }}
	if other.validVerifyProof(proof) {
		t.Fatal("令牌轮换后旧凭证必须失效")
	}

	// 伪造过期时间戳 + 对应合法签名（用内部函数签发后替换时间戳逻辑等价）
	parts := strings.Split(proof, ".")
	if len(parts) != 2 {
		t.Fatalf("凭证格式不对: %q", proof)
	}
	old := time.Now().Unix() - int64(verifyProofTTL/time.Second) - 10
	fake := s.signVerifyProofAt(old)
	if s.validVerifyProof(fake) {
		t.Fatal("超过 TTL 的凭证必须拒绝")
	}
}

func TestHandleWebAuthnGetRequiresVerifyProof(t *testing.T) {
	created, err := GenerateWebAuthnCreateResponse(WebAuthnCreateRequest{
		RPID: "example.com", Origin: "https://example.com",
		Challenge: testChallenge, UserName: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &LocalServer{
		TokenFunc: func() string { return "pair-token-123" },
		GetPasswordsFunc: func() ([]PasswordItem, error) {
			return []PasswordItem{{ID: "1", URL: "https://example.com", Passkey: &created.Passkey}}, nil
		},
	}
	body := `{"rpId":"example.com","origin":"https://example.com","challenge":"` + testChallenge + `"}`
	rec := httptest.NewRecorder()
	s.handleWebAuthnGet(rec, httptest.NewRequest("POST", "/api/webauthn/get", strings.NewReader(body)))
	if rec.Code != 401 {
		t.Fatalf("无二次验证凭证应返回 401，实际 %d: %s", rec.Code, rec.Body.String())
	}

	withProof := body[:len(body)-1] + `,"verifyProof":"` + s.issueVerifyProof() + `"}`
	rec = httptest.NewRecorder()
	s.handleWebAuthnGet(rec, httptest.NewRequest("POST", "/api/webauthn/get", strings.NewReader(withProof)))
	if rec.Code != 200 {
		t.Fatalf("带有效凭证应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp WebAuthnGetResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Response.Signature == "" {
		t.Fatal("签名断言为空")
	}

	badOrigin := `{"rpId":"example.com","origin":"https://evil.test","challenge":"` + testChallenge +
		`","verifyProof":"` + s.issueVerifyProof() + `"}`
	rec = httptest.NewRecorder()
	s.handleWebAuthnGet(rec, httptest.NewRequest("POST", "/api/webauthn/get", strings.NewReader(badOrigin)))
	if rec.Code != 400 {
		t.Fatalf("origin/rpId 不匹配应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}
