package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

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
	clientData := fmt.Sprintf(`{"type":"webauthn.create","challenge":"%s","origin":"%s","crossOrigin":false}`, req.Challenge, req.Origin)
	clientDataB64 := base64.RawURLEncoding.EncodeToString([]byte(clientData))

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
	clientData := fmt.Sprintf(`{"type":"webauthn.get","challenge":"%s","origin":"%s","crossOrigin":false}`, req.Challenge, req.Origin)
	clientDataB64 := base64.RawURLEncoding.EncodeToString([]byte(clientData))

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
