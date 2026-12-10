package core

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Vault file envelope (outer plaintext header + AES-GCM body).
//
// Layout:
//
//	[MAGIC 4B "LPV1"][HDR_VER u16BE=1][HDR_LEN u16BE][HDR_JSON][nonce+ciphertext]
//
// HDR_JSON example: {"hv":1,"schema":2,"kdf":"argon2id-1-64M-4","salt":"base64","enc":"aes256gcm"}
// Salt lives in the header so password-based unlock can derive the key BEFORE decrypting.
// No sensitive data is stored in the header.
//
// Files WITHOUT the magic prefix are legacy v1 files:
// raw nonce+ciphertext of JSON {"items":...,"deletedIds":...} using LegacySalt.

var (
	EnvelopeMagic = []byte{'L', 'P', 'V', '1'}
	// LegacySalt 存量文件使用的固定盐，仅用于读取老文件。新文件一律随机盐。
	LegacySalt = []byte("localpass-static-salt-v1")
)

const (
	EnvelopeHeaderVersion   = 1
	EnvelopeHeaderVersionV2 = 2
	// CurrentSchema 当前写入的数据 schema。Load 遇到更大的 schema 会明确报错。
	CurrentSchema = 2
	// KDFName 新建密钥槽写入的参数名（t=3、128 MiB、p=4）。
	// 必须与 CurrentKDFParams.String() 保持一致，有测试盯着。
	KDFName = "argon2id-3-128M-4"
	// LegacyKDFName 旧槽与 v1 文件头记录的参数名。v1 的密钥是密码直接派生的，
	// 没有可覆盖的参数字段，只能固定按旧参数复现。
	LegacyKDFName = "argon2id-1-64M-4"
	EncName       = "aes256gcm"
)

// EnvelopeHeader 明文头。
//
// hv=1：密码派生密钥直接加密正文，Salt/KDF 用于派生。
// hv=2：正文用随机 DEK 加密，密码与恢复码各占一个「密钥槽」用来包裹 DEK；
// 顶层不再有 Salt/KDF，VID 是这份密码库的标识，供多端判断「是不是同一份库」。
type EnvelopeHeader struct {
	HeaderVersion int    `json:"hv"`
	Schema        int    `json:"schema"`
	KDF           string `json:"kdf,omitempty"`
	Salt          string `json:"salt,omitempty"` // base64，仅 hv=1
	Enc           string `json:"enc"`

	// ---- hv=2 ----
	VaultID string    `json:"vid,omitempty"`
	Created int64     `json:"created,omitempty"`
	Slots   []KeySlot `json:"slots,omitempty"`
}

// GenerateSalt 生成 16 字节随机盐。
func GenerateSalt() ([]byte, error) {
	s := make([]byte, 16)
	if _, err := rand.Read(s); err != nil {
		return nil, err
	}
	return s, nil
}

// HasEnvelope 是否为新格式文件。
func HasEnvelope(blob []byte) bool {
	if len(blob) < 8 {
		return false
	}
	return blob[0] == EnvelopeMagic[0] && blob[1] == EnvelopeMagic[1] &&
		blob[2] == EnvelopeMagic[2] && blob[3] == EnvelopeMagic[3]
}

// EncodeEnvelope 打包：header + Encrypt(key, plaintext)。
func EncodeEnvelope(key, salt []byte, schema int, plaintext []byte) ([]byte, error) {
	hdr := EnvelopeHeader{
		HeaderVersion: EnvelopeHeaderVersion,
		Schema:        schema,
		// v1 正文的密钥由密码按旧参数直接派生，这里必须写旧参数名，不能写 KDFName
		KDF:  LegacyKDFName,
		Salt: base64.StdEncoding.EncodeToString(salt),
		Enc:  EncName,
	}
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	body, err := Encrypt(key, plaintext)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 8+len(hdrJSON)+len(body))
	out = append(out, EnvelopeMagic...)
	var tmp [2]byte
	binary.BigEndian.PutUint16(tmp[:], EnvelopeHeaderVersion)
	out = append(out, tmp[:]...)
	binary.BigEndian.PutUint16(tmp[:], uint16(len(hdrJSON)))
	out = append(out, tmp[:]...)
	out = append(out, hdrJSON...)
	out = append(out, body...)
	return out, nil
}

// EncodeEnvelopeV2 打包 hv=2 文件：明文头（含密钥槽）+ DEK 加密的正文。
func EncodeEnvelopeV2(hdr *EnvelopeHeader, dek, plaintext []byte) ([]byte, error) {
	if hdr == nil {
		return nil, errors.New("缺少文件头")
	}
	if len(hdr.Slots) == 0 {
		return nil, errors.New("文件头没有任何密钥槽，无法再次打开")
	}
	hdr.HeaderVersion = EnvelopeHeaderVersionV2
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	body, err := Encrypt(dek, plaintext)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 8+len(hdrJSON)+len(body))
	out = append(out, EnvelopeMagic...)
	var tmp [2]byte
	binary.BigEndian.PutUint16(tmp[:], uint16(hdr.HeaderVersion))
	out = append(out, tmp[:]...)
	binary.BigEndian.PutUint16(tmp[:], uint16(len(hdrJSON)))
	out = append(out, tmp[:]...)
	out = append(out, hdrJSON...)
	out = append(out, body...)
	return out, nil
}

// PeekEnvelopeHeader 仅解析明文头（不解密）。legacy 文件返回 hdr=nil。
func PeekEnvelopeHeader(blob []byte) (hdr *EnvelopeHeader, bodyOffset int, err error) {
	if !HasEnvelope(blob) {
		return nil, 0, nil
	}
	if len(blob) < 8 {
		return nil, 0, errors.New("vault 文件头损坏：长度不足")
	}
	hv := binary.BigEndian.Uint16(blob[4:6])
	if hv != EnvelopeHeaderVersion && hv != EnvelopeHeaderVersionV2 {
		return nil, 0, fmt.Errorf("vault 文件头版本 %d 不受支持，请升级 LocalPass 后重试", hv)
	}
	hdrLen := int(binary.BigEndian.Uint16(blob[6:8]))
	if len(blob) < 8+hdrLen {
		return nil, 0, errors.New("vault 文件头损坏：header 长度越界")
	}
	var h EnvelopeHeader
	if err := json.Unmarshal(blob[8:8+hdrLen], &h); err != nil {
		return nil, 0, fmt.Errorf("vault 文件头解析失败: %w", err)
	}
	return &h, 8 + hdrLen, nil
}

// DecodeEnvelopeBody 用给定 key 解密 envelope body；同时校验 schema 上限。
func DecodeEnvelopeBody(key, blob []byte) (hdr *EnvelopeHeader, plaintext []byte, err error) {
	h, off, err := PeekEnvelopeHeader(blob)
	if err != nil {
		return nil, nil, err
	}
	if h == nil {
		// Legacy: whole blob is nonce+ciphertext.
		pt, err := Decrypt(key, blob)
		if err != nil {
			return nil, nil, err
		}
		return nil, pt, nil
	}
	if h.Schema > CurrentSchema {
		return nil, nil, fmt.Errorf("vault 数据版本 v%d 高于当前客户端 v%d，请升级 LocalPass 后重试", h.Schema, CurrentSchema)
	}
	pt, err := Decrypt(key, blob[off:])
	if err != nil {
		return nil, nil, err
	}
	return h, pt, nil
}

// SaltFromBlob 从文件 blob 取盐：新格式读头，legacy 返回 LegacySalt。
func SaltFromBlob(blob []byte) ([]byte, error) {
	h, _, err := PeekEnvelopeHeader(blob)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return LegacySalt, nil
	}
	if h.HeaderVersion >= EnvelopeHeaderVersionV2 {
		return nil, errors.New("该密码库已使用信封加密（v2），盐在密钥槽中，需用主密码或恢复码解锁")
	}
	if h.Salt == "" {
		return nil, errors.New("vault 文件头缺失 salt")
	}
	s, err := base64.StdEncoding.DecodeString(h.Salt)
	if err != nil {
		return nil, fmt.Errorf("vault 文件头 salt 非法: %w", err)
	}
	return s, nil
}

// SaltFromBlobMustRead 从文件读盐，失败回退 LegacySalt（biometric 路径密钥已知，盐仅用于后续保存）。
func SaltFromBlobMustRead(path string) ([]byte, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return LegacySalt, err
	}
	return SaltFromBlob(blob)
}
