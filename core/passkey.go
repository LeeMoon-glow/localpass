package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
)

// GeneratePasskey creates a new ECDSA P-256 key pair and a random credential ID.
// This mimics the creation of a WebAuthn passkey.
func GeneratePasskey(rpId, userName string) (*PasskeyData, error) {
	// Generate random Credential ID (usually 16 or 32 bytes)
	credIDBytes := make([]byte, 16)
	if _, err := rand.Read(credIDBytes); err != nil {
		return nil, err
	}
	credentialID := base64.RawURLEncoding.EncodeToString(credIDBytes)

	// Generate random User Handle (usually 16 bytes)
	userHandleBytes := make([]byte, 16)
	if _, err := rand.Read(userHandleBytes); err != nil {
		return nil, err
	}
	userHandle := base64.RawURLEncoding.EncodeToString(userHandleBytes)

	// Generate ECDSA P-256 key pair
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	// Marshal private key to PKCS8
	x509Encoded, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: x509Encoded})

	return &PasskeyData{
		CredentialID: credentialID,
		PrivateKey:   string(pemEncoded),
		RPID:         rpId,
		UserHandle:   userHandle,
		UserName:     userName,
	}, nil
}
