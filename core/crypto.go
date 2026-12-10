package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// KDFParams Argon2id 参数。Memory 单位是 KiB（Argon2 的惯例），128M 即 128*1024。
type KDFParams struct {
	Time    uint32 // 迭代次数 t
	Memory  uint32 // 内存 m（KiB）
	Threads uint8  // 并行度 p
	KeyLen  uint32 // 输出密钥长度
}

var (
	// LegacyKDFParams 是 2.0.4 及更早版本写下的密钥槽所用参数。
	// 读老库必须按它派生，否则密码正确也解不开 —— 这是「改参数」最容易踩的坑。
	LegacyKDFParams = KDFParams{Time: 1, Memory: 64 * 1024, Threads: 4, KeyLen: 32}
	// CurrentKDFParams 新建密钥槽使用：t=3、128 MiB、p=4。
	//
	// 代价约为旧参数的 6 倍（t×m 从 64M 涨到 384M 次块计算），换离线爆破时
	// 每次猜测的成本也涨 6 倍。老库在下次用主密码解锁时会原地升级到这个参数。
	CurrentKDFParams = KDFParams{Time: 3, Memory: 128 * 1024, Threads: 4, KeyLen: 32}
)

// maxKDFMemory 允许的最大派生内存（1 GiB）。参数来自文件头，属于可被篡改的输入：
// 若不设上限，一个写着 16G 的槽会让解锁直接 OOM。
const maxKDFMemory = 1024 * 1024 // KiB

// Sane 判断参数是否在可用范围内（防篡改的槽把进程撑爆，或 t=0 这类非法值）。
func (p KDFParams) Sane() bool {
	return p.Time >= 1 && p.Time <= 16 &&
		p.Memory >= 8*1024 && p.Memory <= maxKDFMemory &&
		p.Threads >= 1 && p.Threads <= 64 &&
		p.KeyLen == 32
}

// String 生成写进文件头的 kdf 字段，格式与旧版本一致：argon2id-<t>-<mem>M-<p>。
func (p KDFParams) String() string {
	mem := p.Memory
	unit := "K"
	if mem%1024 == 0 && mem >= 1024 {
		mem /= 1024
		unit = "M"
	}
	return fmt.Sprintf("argon2id-%d-%d%s-%d", p.Time, mem, unit, p.Threads)
}

// ParseKDFParams 解析文件头里记录的参数。解析不出来时返回 false，
// 调用方一律回退到 LegacyKDFParams —— 老文件里这个字段可能是空的。
func ParseKDFParams(name string) (KDFParams, bool) {
	parts := strings.Split(strings.TrimSpace(name), "-")
	if len(parts) != 4 || !strings.EqualFold(parts[0], "argon2id") {
		return KDFParams{}, false
	}
	t, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil || t == 0 {
		return KDFParams{}, false
	}
	mem, err := parseMemory(parts[2])
	if err != nil || mem == 0 {
		return KDFParams{}, false
	}
	th, err := strconv.ParseUint(parts[3], 10, 8)
	if err != nil || th == 0 {
		return KDFParams{}, false
	}
	return KDFParams{Time: uint32(t), Memory: mem, Threads: uint8(th), KeyLen: 32}, true
}

// parseMemory 解析 "128M" / "64M" / "65536K" 这类写法，统一转成 KiB。
func parseMemory(s string) (uint32, error) {
	if s == "" {
		return 0, errors.New("empty memory")
	}
	num := s
	mult := uint64(1)
	switch s[len(s)-1] {
	case 'k', 'K':
		num = s[:len(s)-1]
	case 'm', 'M':
		num = s[:len(s)-1]
		mult = 1024
	case 'g', 'G':
		num = s[:len(s)-1]
		mult = 1024 * 1024
	}
	n, err := strconv.ParseUint(num, 10, 32)
	if err != nil {
		return 0, err
	}
	v := n * mult
	if v > 1<<32-1 {
		return 0, errors.New("memory too large")
	}
	return uint32(v), nil
}

// DeriveKey 按 **旧参数** 派生 32 字节密钥。
//
// 名字保留是有原因的：v1/legacy 存量文件没有密钥槽、密钥由密码直接派生，
// 而那边没有记录参数的字段，只能固定用旧值，否则老库打不开。
// v2 的密钥槽请用 DeriveKeyWith(secret, salt, 槽里记录的参数)。
func DeriveKey(password string, salt []byte) []byte {
	return DeriveKeyWith(password, salt, LegacyKDFParams)
}

// DeriveKeyWith 按指定参数派生密钥。
func DeriveKeyWith(password string, salt []byte, p KDFParams) []byte {
	return argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
}

// Encrypt encrypts plaintext using AES-256-GCM.
func Encrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	aesgcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, aesgcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	ciphertext := aesgcm.Seal(nil, nonce, plaintext, nil)
	// Prepend nonce to the ciphertext
	return append(nonce, ciphertext...), nil
}

// Decrypt decrypts ciphertext using AES-256-GCM.
func Decrypt(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	aesgcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	if len(ciphertext) < aesgcm.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}

	nonce, actualCiphertext := ciphertext[:aesgcm.NonceSize()], ciphertext[aesgcm.NonceSize():]
	return aesgcm.Open(nil, nonce, actualCiphertext, nil)
}
