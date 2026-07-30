package core

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// GenerateTOTP generates a standard 6-digit TOTP code for the given base32 secret.
func GenerateTOTP(secret string) (string, error) {
	secret = strings.ToUpper(strings.ReplaceAll(secret, " ", ""))
	// Some secrets omit padding
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		// Fallback to standard decoding with padding
		key, err = base32.StdEncoding.DecodeString(secret)
		if err != nil {
			return "", err
		}
	}

	epochSeconds := time.Now().Unix()
	timeStep := epochSeconds / 30

	msg := make([]byte, 8)
	binary.BigEndian.PutUint64(msg, uint64(timeStep))

	h := hmac.New(sha1.New, key)
	h.Write(msg)
	hash := h.Sum(nil)

	offset := hash[len(hash)-1] & 0x0f
	binaryCode := binary.BigEndian.Uint32(hash[offset : offset+4])
	binaryCode &= 0x7fffffff
	code := binaryCode % 1000000

	return fmt.Sprintf("%06d", code), nil
}
