package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"strconv"
	"strings"
	"time"
)

const (
	// verifyProofTTL 是二次验证凭证的有效期：足够完成一次生物识别后的 Passkey 签名，
	// 又不至于让凭证长期留在请求日志或离线队列里被重放。
	verifyProofTTL     = 60 * time.Second
	verifyProofKeyInfo = "localpass:verify-proof-key:v1"
	verifyProofMACInfo = "localpass:verify-proof-mac:v1"
)

// issueVerifyProof 在 Touch ID / 主密码验证通过后签发短时凭证。
//
// 凭证格式为 "<unix秒>.<base64url(HMAC-SHA256)>"：
//   - HMAC 密钥由当前扩展配对令牌经 HKDF 派生，与令牌绑定；令牌轮换后旧凭证自动失效；
//   - 不保存服务端状态，重启后仍在有效期内（但无法伪造，因为令牌不变时密钥不变）；
//   - 不携带用户名、站点等隐私信息。
func (s *LocalServer) issueVerifyProof() string {
	return s.signVerifyProofAt(time.Now().Unix())
}

// signVerifyProofAt 以指定时间戳签发凭证（供测试覆盖过期场景）。
func (s *LocalServer) signVerifyProofAt(ts int64) string {
	token := s.token()
	if token == "" {
		return ""
	}
	key, err := deriveKey([]byte(token), nil, verifyProofKeyInfo)
	if err != nil {
		return ""
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(ts))
	mac := hmac.New(sha256.New, key)
	mac.Write(buf[:])
	mac.Write([]byte(verifyProofMACInfo))
	return strconv.FormatInt(ts, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// validVerifyProof 校验证书是否由本机签发、未过期且与当前令牌匹配。
func (s *LocalServer) validVerifyProof(proof string) bool {
	proof = strings.TrimSpace(proof)
	if proof == "" || s == nil {
		return false
	}
	tsStr, sigStr, ok := strings.Cut(proof, ".")
	if !ok {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	now := time.Now().Unix()
	// 允许 2 秒时钟前瞻，超出 TTL 即拒绝；这里不依赖单调时钟，因为凭证跨请求传递。
	if ts > now+2 || now-ts > int64(verifyProofTTL/time.Second) {
		return false
	}
	key, err := deriveKey([]byte(s.token()), nil, verifyProofKeyInfo)
	if err != nil {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(ts))
	mac := hmac.New(sha256.New, key)
	mac.Write(buf[:])
	mac.Write([]byte(verifyProofMACInfo))
	return hmac.Equal(sig, mac.Sum(nil))
}
