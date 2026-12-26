package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/url"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

// webAuthnClientData 是 WebAuthn 规范要求的 clientDataJSON 结构。
// 用 json.Marshal 而不是字符串拼接：不可信字段里的引号/反斜杠/控制字符
// 必须被正确转义，否则会生成非法 JSON 甚至注入额外字段。
type webAuthnClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func marshalWebAuthnClientData(typ, challenge, origin string) ([]byte, error) {
	return json.Marshal(webAuthnClientData{
		Type:        typ,
		Challenge:   challenge,
		Origin:      origin,
		CrossOrigin: false,
	})
}

// normalizeWebAuthnRPID 统一 rpId 的大小写与尾点，避免同站点因格式差异产生多份凭据。
func normalizeWebAuthnRPID(rpID string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rpID), "."))
}

// validWebAuthnChallenge 校验 Base64URL 编码的 challenge，避免超长或畸形输入进入签名载荷。
func validWebAuthnChallenge(s string) bool {
	if len(s) == 0 || len(s) > 512 {
		return false
	}
	for _, r := range s {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '=') {
			return false
		}
	}
	_, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	return err == nil
}

// validateWebAuthnOrigin 校验 rpId 与 origin 的归属关系。
//
// WebAuthn 规范要求 rpId 必须是 origin 的有效域（同源或其父域），且不能是公共后缀。
// 没有这层校验时，持本地令牌的调用方可以拿任意站点的 origin 给已有 passkey 签名，
// 或往库里写入任意 rpId 的伪造凭据。错误信息不回显不可信输入，避免污染审计日志。
func validateWebAuthnOrigin(rpID, origin, challenge string) error {
	if rpID != "localhost" && (rpID == "" || isPublicSuffix(rpID)) {
		return fmt.Errorf("无效的 rpId：必须是可注册域或 localhost")
	}
	if strings.ContainsAny(rpID, " :/@\\?#*%") || strings.Contains(rpID, "://") {
		return fmt.Errorf("无效的 rpId：包含非法字符")
	}
	if !validWebAuthnChallenge(challenge) {
		return fmt.Errorf("无效的 challenge：需要 base64url 编码")
	}
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("无效的 origin")
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("无效的 origin：不应包含路径")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(scheme == "http" && rpID == "localhost") {
		return fmt.Errorf("不受信任的 origin：仅支持 https（localhost 允许 http）")
	}
	host := strings.ToLower(u.Hostname())
	if host != rpID && !strings.HasSuffix(host, "."+rpID) {
		return fmt.Errorf("origin 与 rpId 不匹配")
	}
	return nil
}

type WebAuthnCreateRequest struct {
	RPID            string `json:"rpId"`
	RPName          string `json:"rpName"`
	UserID          string `json:"userId"`
	UserName        string `json:"userName"`
	UserDisplayName string `json:"userDisplayName"`
	Challenge       string `json:"challenge"` // Base64URL
	Origin          string `json:"origin"`
}

type WebAuthnCreateResponse struct {
	ID        string   `json:"id"`
	RawID     string   `json:"rawId"` // Base64URL
	Type      string   `json:"type"`  // "public-key"
	ClientExt struct{} `json:"clientExtensionResults"`
	Response  struct {
		AttestationObject string `json:"attestationObject"` // Base64URL
		ClientDataJSON    string `json:"clientDataJSON"`    // Base64URL
	} `json:"response"`

	// Our internal passkey to save
	Passkey PasskeyData `json:"-"`
}

// GenerateWebAuthnCreateResponse generates a mock but valid WebAuthn attestation
func GenerateWebAuthnCreateResponse(req WebAuthnCreateRequest) (*WebAuthnCreateResponse, error) {
	req.RPID = normalizeWebAuthnRPID(req.RPID)
	req.Origin = strings.TrimSpace(req.Origin)
	if err := validateWebAuthnOrigin(req.RPID, req.Origin, req.Challenge); err != nil {
		return nil, err
	}

	// 1. Generate Private Key
	pk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	x509Encoded, _ := x509.MarshalPKCS8PrivateKey(pk)
	pemEncoded := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: x509Encoded}))

	// 2. Generate random Credential ID
	credID := make([]byte, 16)
	rand.Read(credID)
	credIDB64 := base64.RawURLEncoding.EncodeToString(credID)

	// 3. ClientDataJSON
	clientData, err := marshalWebAuthnClientData("webauthn.create", req.Challenge, req.Origin)
	if err != nil {
		return nil, err
	}
	clientDataB64 := base64.RawURLEncoding.EncodeToString(clientData)

	// 4. AuthenticatorData
	rpIDHash := sha256.Sum256([]byte(req.RPID))
	flags := byte(0x45) // UP (0) | UV (2) | AT (6) = 1 + 4 + 64 = 69 = 0x45

	authData := make([]byte, 37)
	copy(authData[0:32], rpIDHash[:])
	authData[32] = flags
	binary.BigEndian.PutUint32(authData[33:37], 1) // SignCount = 1

	// Attested Credential Data
	aaguid := make([]byte, 16) // Zero AAGUID
	credIDLen := make([]byte, 2)
	binary.BigEndian.PutUint16(credIDLen, uint16(len(credID)))

	// COSE Key (Map) — x/y 必须 32 字节前导 0 填充，否则 Google 等服务端会因公钥长度校验失败
	xBytes := make([]byte, 32)
	yBytes := make([]byte, 32)
	pk.X.FillBytes(xBytes)
	pk.Y.FillBytes(yBytes)
	coseKey := map[int]interface{}{
		1:  2,      // kty: EC2
		3:  -7,     // alg: ES256
		-1: 1,      // crv: P-256
		-2: xBytes, // x 32 bytes
		-3: yBytes, // y 32 bytes
	}
	encMode, _ := cbor.CanonicalEncOptions().EncMode()
	coseKeyBytes, _ := encMode.Marshal(coseKey)

	attestedData := append(aaguid, credIDLen...)
	attestedData = append(attestedData, credID...)
	attestedData = append(attestedData, coseKeyBytes...)

	authData = append(authData, attestedData...)

	// 5. Attestation Object — 使用 Canonical CBOR 保证确定性编码
	attObj := map[string]interface{}{
		"fmt":      "none",
		"authData": authData,
		"attStmt":  map[string]interface{}{},
	}
	attObjBytes, _ := encMode.Marshal(attObj)
	attObjB64 := base64.RawURLEncoding.EncodeToString(attObjBytes)

	resp := &WebAuthnCreateResponse{
		ID:    credIDB64,
		RawID: credIDB64,
		Type:  "public-key",
	}
	resp.Response.AttestationObject = attObjB64
	resp.Response.ClientDataJSON = clientDataB64

	resp.Passkey = PasskeyData{
		CredentialID: credIDB64,
		PrivateKey:   pemEncoded,
		RPID:         req.RPID,
		UserHandle:   req.UserID,
		UserName:     req.UserName,
	}

	return resp, nil
}

type WebAuthnGetRequest struct {
	RPID         string `json:"rpId"`
	Challenge    string `json:"challenge"` // Base64URL
	Origin       string `json:"origin"`
	CredentialID string `json:"credentialId,omitempty"`
	VerifyProof  string `json:"verifyProof,omitempty"` // /api/verify 签发的短时二次验证凭证
}

type WebAuthnGetResponse struct {
	ID        string   `json:"id"`
	RawID     string   `json:"rawId"`
	Type      string   `json:"type"` // "public-key"
	ClientExt struct{} `json:"clientExtensionResults"`
	Response  struct {
		AuthenticatorData string `json:"authenticatorData"` // Base64URL
		ClientDataJSON    string `json:"clientDataJSON"`    // Base64URL
		Signature         string `json:"signature"`         // Base64URL
		UserHandle        string `json:"userHandle"`        // Base64URL
	} `json:"response"`
}

func GenerateWebAuthnGetResponse(req WebAuthnGetRequest, passkey *PasskeyData) (*WebAuthnGetResponse, error) {
	req.RPID = normalizeWebAuthnRPID(req.RPID)
	req.Origin = strings.TrimSpace(req.Origin)
	if err := validateWebAuthnOrigin(req.RPID, req.Origin, req.Challenge); err != nil {
		return nil, err
	}
	if passkey == nil || normalizeWebAuthnRPID(passkey.RPID) != req.RPID {
		return nil, fmt.Errorf("passkey 与请求的 rpId 不匹配")
	}

	// Parse private key
	block, _ := pem.Decode([]byte(passkey.PrivateKey))
	if block == nil {
		return nil, fmt.Errorf("failed to decode private key pem")
	}
	privKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ecdsaPriv, ok := privKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an ecdsa key")
	}

	// 1. ClientDataJSON
	clientData, err := marshalWebAuthnClientData("webauthn.get", req.Challenge, req.Origin)
	if err != nil {
		return nil, err
	}
	clientDataB64 := base64.RawURLEncoding.EncodeToString(clientData)

	// 2. AuthenticatorData
	rpIDHash := sha256.Sum256([]byte(req.RPID))
	flags := byte(0x05) // UP (1) | UV (4) = 5

	authData := make([]byte, 37)
	copy(authData[0:32], rpIDHash[:])
	authData[32] = flags
	binary.BigEndian.PutUint32(authData[33:37], 2) // SignCount

	// 3. Signature over (authData + sha256(clientDataJSON))
	clientDataHash := sha256.Sum256([]byte(clientData))
	sigData := append(authData, clientDataHash[:]...)

	hashed := sha256.Sum256(sigData)
	sig, err := ecdsa.SignASN1(rand.Reader, ecdsaPriv, hashed[:])
	if err != nil {
		return nil, err
	}

	resp := &WebAuthnGetResponse{
		ID:    passkey.CredentialID,
		RawID: passkey.CredentialID,
		Type:  "public-key",
	}
	resp.Response.AuthenticatorData = base64.RawURLEncoding.EncodeToString(authData)
	resp.Response.ClientDataJSON = clientDataB64
	resp.Response.Signature = base64.RawURLEncoding.EncodeToString(sig)
	resp.Response.UserHandle = passkey.UserHandle

	return resp, nil
}
