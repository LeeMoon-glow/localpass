package core

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 信封加密（v2）：文件正文用随机数据密钥 DEK 加密，密码只负责「包裹 DEK」。
//
//	密码 ──Argon2id(salt)──▶ KEK ──AES-GCM──▶ 包裹后的 DEK（存在文件头）
//	                                      └─▶ DEK 解密正文
//
// 这样带来三个能力：
//  1. 改主密码只重新包裹 32 字节的 DEK，正文一个字节都不用重写；
//  2. 同一份库可以有多个「密钥槽」：主密码、恢复码，任一可用即可解锁；
//  3. 新设备只要拿到云端文件头的槽 + 正确的密码或恢复码，就能接入已有库，
//     不再需要「先复制 vault.dat」。
type VaultKey struct {
	// DEK 数据密钥（32B）。v1 文件未升级时它就是密码派生出的密钥。
	DEK []byte
	// Header 为 nil 表示这份文件还是 v1 格式（只认密码派生，尚无恢复码能力）。
	Header *EnvelopeHeader
	// Salt 仅 v1 模式使用；升级到 v2 后由密钥槽各自持有盐。
	Salt []byte
}

// 密钥槽类型
const (
	SlotPassword = "password"
	SlotRecovery = "recovery"
)

// KeySlot 一个密钥槽：用某种凭据包裹 DEK。
type KeySlot struct {
	Type    string `json:"t"`   // password | recovery
	KDF     string `json:"kdf"` // argon2id-1-64M-4
	Salt    string `json:"salt"`
	Wrapped string `json:"wrapped"` // base64(nonce || AES-GCM(DEK))
	// Ts 该槽的创建时间（UnixMilli）。多端同步时按类型取较新的槽：
	// 没有它，用过旧主密码的设备会把自己的旧槽推回云端，把改密覆盖掉。
	Ts int64 `json:"ts,omitempty"`
}

// IsV2 是否已是信封加密格式。
func (k *VaultKey) IsV2() bool { return k != nil && k.Header != nil && k.Header.HeaderVersion >= 2 }

// VaultID 库标识；v1 文件为空（升级后生成）。
func (k *VaultKey) VaultID() string {
	if k.Header == nil {
		return ""
	}
	return k.Header.VaultID
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// ---- 恢复码 ----

// recoveryEntropyBytes 恢复码随机熵：20 字节 → base32 32 字符，约 106 位。
const recoveryEntropyBytes = 20

var b32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// newRecoveryCode 生成恢复码：返回规范形式（32 位大写字母数字）与展示形式（每 4 位加连字符）。
func newRecoveryCode() (normalized, display string, err error) {
	raw, err := randomBytes(recoveryEntropyBytes)
	if err != nil {
		return "", "", err
	}
	normalized = b32NoPad.EncodeToString(raw)
	var b strings.Builder
	for i := 0; i < len(normalized); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(normalized[i : i+4])
	}
	return normalized, b.String(), nil
}

// NormalizeRecoveryCode 把用户输入整理成规范形式（去掉连字符/空格，转大写）。
func NormalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range code {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 密钥槽 ----

func wrapDEK(kek, dek []byte) (string, error) {
	blob, err := Encrypt(kek, dek)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(blob), nil
}

func unwrapDEK(kek []byte, wrapped string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(wrapped)
	if err != nil {
		return nil, fmt.Errorf("密钥槽损坏: %w", err)
	}
	dek, err := Decrypt(kek, raw)
	if err != nil {
		return nil, err
	}
	if len(dek) != 32 {
		return nil, errors.New("密钥长度异常")
	}
	return dek, nil
}

// buildSlot 用给定凭据派生 KEK 并包裹 DEK。
// 新槽一律使用 CurrentKDFParams，并把参数名写进槽里 —— 将来再调参数时，
// 老槽仍然能按自己记录的参数解开。
func buildSlot(slotType, secret string, dek []byte) (KeySlot, error) {
	return buildSlotWith(CurrentKDFParams, slotType, secret, dek)
}

// buildSlotWith 用指定参数包裹 DEK。分开写是为了让测试能造出「旧参数的槽」，
// 验证老库仍可打开、以及升级后旧客户端确实解不开。
func buildSlotWith(params KDFParams, slotType, secret string, dek []byte) (KeySlot, error) {
	salt, err := GenerateSalt()
	if err != nil {
		return KeySlot{}, err
	}
	kek := DeriveKeyWith(secret, salt, params)
	wrapped, err := wrapDEK(kek, dek)
	if err != nil {
		return KeySlot{}, err
	}
	return KeySlot{
		Type:    slotType,
		KDF:     params.String(),
		Salt:    base64.StdEncoding.EncodeToString(salt),
		Wrapped: wrapped,
		Ts:      time.Now().UnixMilli(),
	}, nil
}

// slotParams 取某个槽实际使用的 KDF 参数。
// 字段为空或解析不出来时回退旧参数：2.0.4 及更早的槽里写的就是旧值，
// 更老的实现甚至可能没写这个字段，都必须按旧参数派生才解得开。
func slotParams(slot KeySlot) KDFParams {
	if p, ok := ParseKDFParams(slot.KDF); ok && p.Sane() {
		return p
	}
	return LegacyKDFParams
}

func slotSalt(slot KeySlot) ([]byte, error) {
	s, err := base64.StdEncoding.DecodeString(slot.Salt)
	if err != nil {
		return nil, fmt.Errorf("密钥槽盐非法: %w", err)
	}
	return s, nil
}

// FindPasswordSlot 暴露给上层读取密码槽（例如展示/记录当前 KDF 参数）。
func (h *EnvelopeHeader) FindPasswordSlot() *KeySlot { return h.activeSlot(SlotPassword) }

// FindRecoverySlot 暴露给上层判断「远端库能否用恢复码接入」。
// 已移除的恢复码会留一个墓碑槽（Wrapped 为空），不能算作可用。
func (h *EnvelopeHeader) FindRecoverySlot() *KeySlot { return h.activeSlot(SlotRecovery) }

// findSlot 返回某个类型的第一个槽（含墓碑）。
func (h *EnvelopeHeader) findSlot(t string) *KeySlot {
	for i := range h.Slots {
		if h.Slots[i].Type == t {
			return &h.Slots[i]
		}
	}
	return nil
}

// activeSlot 返回某个类型真正可用的槽：Wrapped 为空的是「已移除」墓碑，跳过。
//
// 为什么要有墓碑：MergeSlots 只能「采用更新的槽」，没有删除语义。用户在一台
// 设备上移除恢复码后，另一台仍持有旧槽的设备一同步就会把它推回来 —— 用户以为
// 已经删掉的恢复码悄悄复活。留一个 Ts 更新的空槽，删除才能像条目墓碑一样传播。
func (h *EnvelopeHeader) activeSlot(t string) *KeySlot {
	for i := range h.Slots {
		if h.Slots[i].Type == t && h.Slots[i].Wrapped != "" {
			return &h.Slots[i]
		}
	}
	return nil
}

// ---- 生命周期 ----

// NewVaultKey 全新密码库：随机 DEK + 随机盐 + 密码槽。
func NewVaultKey(password string) (*VaultKey, error) {
	dek, err := randomBytes(32)
	if err != nil {
		return nil, err
	}
	slot, err := buildSlot(SlotPassword, password, dek)
	if err != nil {
		return nil, err
	}
	return &VaultKey{
		DEK: dek,
		Header: &EnvelopeHeader{
			HeaderVersion: EnvelopeHeaderVersionV2,
			Schema:        CurrentSchema,
			Enc:           EncName,
			VaultID:       uuid.New().String(),
			Created:       time.Now().UnixMilli(),
			Slots:         []KeySlot{slot},
		},
	}, nil
}

// OpenVaultKey 用主密码打开一份文件（v2 走密钥槽，v1/legacy 走派生密钥）。
// 返回的 VaultKey 在 v1 情况下 Header 为 nil，调用方可用 Upgrade 升级。
func OpenVaultKey(blob []byte, password string) (*VaultKey, error) {
	hdr, _, err := PeekEnvelopeHeader(blob)
	if err != nil {
		return nil, err
	}
	if hdr == nil {
		// 无信封的老文件：固定盐
		return &VaultKey{DEK: DeriveKey(password, LegacySalt), Salt: LegacySalt}, nil
	}
	if hdr.HeaderVersion < EnvelopeHeaderVersionV2 {
		salt, err := SaltFromBlob(blob)
		if err != nil {
			return nil, err
		}
		return &VaultKey{DEK: DeriveKey(password, salt), Salt: salt}, nil
	}

	slot := hdr.activeSlot(SlotPassword)
	if slot == nil {
		return nil, errors.New("该密码库没有主密码槽，可能只保留了恢复码，请用恢复码解锁")
	}
	salt, err := slotSalt(*slot)
	if err != nil {
		return nil, err
	}
	dek, err := unwrapDEK(DeriveKeyWith(password, salt, slotParams(*slot)), slot.Wrapped)
	if err != nil {
		return nil, err
	}
	return &VaultKey{DEK: dek, Header: hdr}, nil
}

// OpenVaultKeyWithSecret 先用主密码、再用恢复码尝试打开（用于跨设备接入旧库）。
// matched 返回命中的槽类型。
func OpenVaultKeyWithSecret(blob []byte, secret string) (vk *VaultKey, matched string, err error) {
	hdr, _, perr := PeekEnvelopeHeader(blob)
	if perr != nil {
		return nil, "", perr
	}
	if hdr == nil || hdr.HeaderVersion < EnvelopeHeaderVersionV2 {
		k, err := OpenVaultKey(blob, secret)
		if err != nil {
			return nil, "", err
		}
		return k, SlotPassword, nil
	}

	if slot := hdr.activeSlot(SlotPassword); slot != nil {
		if salt, err := slotSalt(*slot); err == nil {
			if dek, err := unwrapDEK(DeriveKeyWith(secret, salt, slotParams(*slot)), slot.Wrapped); err == nil {
				return &VaultKey{DEK: dek, Header: hdr}, SlotPassword, nil
			}
		}
	}
	code := NormalizeRecoveryCode(secret)
	for _, slot := range hdr.Slots {
		// 墓碑槽（Wrapped 为空）表示恢复码已被移除，不能再用
		if slot.Type != SlotRecovery || slot.Wrapped == "" {
			continue
		}
		salt, err := slotSalt(slot)
		if err != nil {
			continue
		}
		if dek, err := unwrapDEK(DeriveKeyWith(code, salt, slotParams(slot)), slot.Wrapped); err == nil {
			return &VaultKey{DEK: dek, Header: hdr, Salt: nil}, SlotRecovery, nil
		}
	}
	return nil, "", errors.New("主密码与恢复码都无法解开该密码库")
}

// KeyFromBlob 已知 DEK（生物识别从钥匙串取出）时，仅读明文头构造 VaultKey。
func KeyFromBlob(blob []byte, dek []byte) (*VaultKey, error) {
	hdr, _, err := PeekEnvelopeHeader(blob)
	if err != nil {
		return nil, err
	}
	if hdr == nil || hdr.HeaderVersion < EnvelopeHeaderVersionV2 {
		salt, err := SaltFromBlob(blob)
		if err != nil {
			return nil, err
		}
		return &VaultKey{DEK: dek, Salt: salt}, nil
	}
	return &VaultKey{DEK: dek, Header: hdr}, nil
}

// Seal 用 DEK 加密正文并写出完整文件（v1 模式则沿用原格式）。
func (k *VaultKey) Seal(plaintext []byte) ([]byte, error) {
	if !k.IsV2() {
		salt := k.Salt
		if salt == nil {
			salt = LegacySalt
		}
		return EncodeEnvelope(k.DEK, salt, CurrentSchema, plaintext)
	}
	k.Header.Schema = CurrentSchema
	k.Header.Enc = EncName
	if k.Header.HeaderVersion == 0 {
		k.Header.HeaderVersion = EnvelopeHeaderVersionV2
	}
	return EncodeEnvelopeV2(k.Header, k.DEK, plaintext)
}

// Unseal 解密文件正文。
func (k *VaultKey) Unseal(blob []byte) ([]byte, error) {
	_, off, err := PeekEnvelopeHeader(blob)
	if err != nil {
		return nil, err
	}
	if off == 0 {
		return Decrypt(k.DEK, blob) // legacy：整块密文
	}
	return Decrypt(k.DEK, blob[off:])
}

// VerifyPassword 校验主密码（比对密钥槽，而不是比对派生密钥本身）。
func (k *VaultKey) VerifyPassword(password string) bool {
	if !k.IsV2() {
		salt := k.Salt
		if salt == nil {
			salt = LegacySalt
		}
		return string(DeriveKey(password, salt)) == string(k.DEK)
	}
	slot := k.Header.findSlot(SlotPassword)
	if slot == nil {
		return false
	}
	salt, err := slotSalt(*slot)
	if err != nil {
		return false
	}
	dek, err := unwrapDEK(DeriveKeyWith(password, salt, slotParams(*slot)), slot.Wrapped)
	return err == nil && string(dek) == string(k.DEK)
}

// Upgrade 把 v1 文件升级到 v2：DEK 保持不变，仅新增密码槽，正文无需重写。
func (k *VaultKey) Upgrade(password string) error {
	if k.IsV2() {
		return nil
	}
	slot, err := buildSlot(SlotPassword, password, k.DEK)
	if err != nil {
		return err
	}
	k.Header = &EnvelopeHeader{
		HeaderVersion: EnvelopeHeaderVersionV2,
		Schema:        CurrentSchema,
		Enc:           EncName,
		VaultID:       uuid.New().String(),
		Created:       time.Now().UnixMilli(),
		Slots:         []KeySlot{slot},
	}
	k.Salt = nil
	return nil
}

// ChangePassword 只替换密码槽，DEK 与正文不变。要求已是 v2。
func (k *VaultKey) ChangePassword(newPassword string) error {
	if !k.IsV2() {
		return errors.New("当前密码库尚未升级到信封加密格式")
	}
	slot, err := buildSlot(SlotPassword, newPassword, k.DEK)
	if err != nil {
		return err
	}
	slots := make([]KeySlot, 0, len(k.Header.Slots)+1)
	slots = append(slots, slot)
	for _, s := range k.Header.Slots {
		if s.Type != SlotPassword {
			slots = append(slots, s)
		}
	}
	k.Header.Slots = slots
	return nil
}

// KDFUpToDate 密码槽是否已经用当前参数包裹。
// 老库（t=1、64 MiB）在下次输入主密码解锁时可以就地升级。
func (k *VaultKey) KDFUpToDate() bool {
	if !k.IsV2() {
		return false
	}
	slot := k.Header.activeSlot(SlotPassword)
	if slot == nil {
		return false
	}
	p, ok := ParseKDFParams(slot.KDF)
	return ok && p == CurrentKDFParams
}

// RefreshPasswordSlot 用当前 KDF 参数重新包裹同一把 DEK。
//
// 只替换密码槽，DEK 与正文都不动，所以其它设备的密钥槽仍然可用；
// Ts 会更新，多端同步时按「取较新的槽」覆盖掉旧参数的槽。
// 注意：升级后旧版本客户端（只会按固定旧参数派生）将解不开这份库。
func (k *VaultKey) RefreshPasswordSlot(password string) error {
	if !k.IsV2() {
		return errors.New("当前密码库尚未升级到信封加密格式")
	}
	if !k.VerifyPassword(password) {
		return errors.New("主密码不正确，无法升级密钥槽参数")
	}
	slot, err := buildSlot(SlotPassword, password, k.DEK)
	if err != nil {
		return err
	}
	slots := make([]KeySlot, 0, len(k.Header.Slots)+1)
	for _, s := range k.Header.Slots {
		if s.Type != SlotPassword {
			slots = append(slots, s)
		}
	}
	slots = append(slots, slot)
	k.Header.Slots = slots
	return nil
}

// AddRecovery 生成恢复码并写入新槽（已有恢复槽会被替换）。
// 返回展示用的恢复码，只在此刻可见。
func (k *VaultKey) AddRecovery() (string, error) {
	if !k.IsV2() {
		return "", errors.New("当前密码库尚未升级到信封加密格式")
	}
	normalized, display, err := newRecoveryCode()
	if err != nil {
		return "", err
	}
	slot, err := buildSlot(SlotRecovery, normalized, k.DEK)
	if err != nil {
		return "", err
	}
	slots := make([]KeySlot, 0, len(k.Header.Slots)+1)
	for _, s := range k.Header.Slots {
		if s.Type != SlotRecovery {
			slots = append(slots, s)
		}
	}
	slots = append(slots, slot)
	k.Header.Slots = slots
	return display, nil
}

// HasRecovery 是否已设置恢复码（墓碑槽不算）。
func (k *VaultKey) HasRecovery() bool {
	return k.IsV2() && k.Header.activeSlot(SlotRecovery) != nil
}

// RemoveRecovery 移除恢复码槽：写一个空槽墓碑，让删除也能传播到其它设备。
func (k *VaultKey) RemoveRecovery() error {
	if !k.IsV2() {
		return errors.New("当前密码库尚未升级到信封加密格式")
	}
	if k.Header.activeSlot(SlotPassword) == nil {
		return errors.New("密码库缺少主密码槽，无法移除恢复码")
	}
	slots := make([]KeySlot, 0, len(k.Header.Slots)+1)
	for _, s := range k.Header.Slots {
		if s.Type != SlotRecovery {
			slots = append(slots, s)
		}
	}
	slots = append(slots, KeySlot{
		Type: SlotRecovery, KDF: KDFName, Ts: time.Now().UnixMilli(), // Wrapped 为空 = 墓碑
	})
	k.Header.Slots = slots
	return nil
}

// MergeSlots 用远端头部里更新的密钥槽替换本地对应类型（按 Ts 比较）。
//
// 场景：A 改了主密码并把新槽推到云端；B 还拿着旧密码解锁，同步时若不采纳新槽，
// B 下次落盘就会把旧槽写回云端，把改密悄悄撤销。DEK 相同，所以两边都能解开，
// 只有密钥槽会来回覆盖 —— 必须按时间取新。
func (k *VaultKey) MergeSlots(remote *EnvelopeHeader) bool {
	if !k.IsV2() || remote == nil || remote.HeaderVersion < EnvelopeHeaderVersionV2 {
		return false
	}
	changed := false
	for _, t := range []string{SlotPassword, SlotRecovery} {
		rs := remote.findSlot(t)
		if rs == nil {
			continue
		}
		// 不认识的新 KDF（未来的版本调了参数/换了算法）不要采纳：
		// 采纳了也解不开，等于把自己锁在门外。保留本机能解开的槽更安全。
		if rs.Wrapped != "" {
			p, ok := ParseKDFParams(rs.KDF)
			if !ok || !p.Sane() {
				continue
			}
		}
		ls := k.Header.findSlot(t)
		if ls != nil && ls.Ts >= rs.Ts {
			continue
		}
		// 替换该类型的所有槽（保留其它类型不变）
		slots := make([]KeySlot, 0, len(k.Header.Slots)+1)
		for _, s := range k.Header.Slots {
			if s.Type != t {
				slots = append(slots, s)
			}
		}
		slots = append(slots, *rs)
		k.Header.Slots = slots
		changed = true
	}
	return changed
}

// HeaderJSON 便于诊断/测试查看头部内容。
func (k *VaultKey) HeaderJSON() string {
	if k.Header == nil {
		return "{}"
	}
	b, _ := json.Marshal(k.Header)
	return string(b)
}
