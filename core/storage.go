package core

import (
	"encoding/json"
	"fmt"
	"os"
)

// Vault 单文件密码库。schemaVersion 内外双记（文件头 + JSON 体），方便日后兼容。
type Vault struct {
	SchemaVersion int            `json:"schemaVersion"`
	Items         []PasswordItem `json:"items"`
	OpLog         []Operation    `json:"oplog,omitempty"`
	// DeletedIDs 仅用于读取 v1 存量文件，新写入不再使用（删除改走 DeletedAt 墓碑 + 回放恢复）。
	DeletedIDs []string `json:"deletedIds,omitempty"`
	// PurgedIDs 物理删除（彻底清除）留下的「已清除」标记：ID → 清除时间。
	//
	// 软删除靠 DeletedAt 墓碑传播，硬删除把条目整个摘掉、云端那份就再也对不上，
	// 下次合并按 ID 并集时会被原样带回来（清理占位记录反复失败就是这个原因）。
	// 有了这张表，合并时能把「已清除」的 ID 拦住；若对方在清除时间之后又改过该条目
	// （maxFieldTs > 清除时间），视为重新使用，标记失效、条目保留。
	PurgedIDs map[string]int64 `json:"purgedIds,omitempty"`
}

// PasswordHistory v1 遗留的单字段历史（已废弃，仅读取兼容；新写入不再产生）。
type PasswordHistory struct {
	Password  string `json:"password"`
	Timestamp int64  `json:"timestamp"`
}

type PasskeyData struct {
	CredentialID string `json:"credentialId"`
	PrivateKey   string `json:"privateKey"`
	RPID         string `json:"rpId"`
	UserHandle   string `json:"userHandle,omitempty"`
	UserName     string `json:"userName,omitempty"`
}

type PasswordItem struct {
	ID         string            `json:"id"`
	Type       string            `json:"type,omitempty"` // "password", "passkey", "secure_note", "credit_card"
	Title      string            `json:"title"`
	Username   string            `json:"username"`
	Password   string            `json:"password"`
	URL        string            `json:"url,omitempty"`
	Notes      string            `json:"notes,omitempty"`
	IsFavorite bool              `json:"isFavorite"`
	TOTPSecret string            `json:"totpSecret,omitempty"`
	Tags       []string          `json:"tags,omitempty"`
	History    []PasswordHistory `json:"history,omitempty"` // v1 遗留，读取后迁移进 Versions
	UpdatedAt  int64             `json:"updatedAt,omitempty"`
	CreatedAt  int64             `json:"createdAt,omitempty"`
	Passkey    *PasskeyData      `json:"passkey,omitempty"`

	// ---- v2 新增 ----
	// IdentityKey 同平台同账号判重键：type|归一化host|归一化用户名。
	IdentityKey string `json:"identityKey,omitempty"`
	// Version 本条目单调版本号，每次变更 +1。
	Version int64 `json:"ver,omitempty"`
	// DeletedAt 非空表示已删除（墓碑），靠回放恢复，不物理删除。UnixMilli。
	DeletedAt *int64 `json:"deletedAt,omitempty"`
	// FieldTs 每个跟踪字段的最后修改时间（UnixMilli），字段级合并依据。
	FieldTs map[string]int64 `json:"fieldTs,omitempty"`
	// Versions 全量变更版本链，无限保留。
	Versions []ItemVersion `json:"versions,omitempty"`
}

// IsDeleted 是否为墓碑条目。
func (it *PasswordItem) IsDeleted() bool {
	return it.DeletedAt != nil
}

// NewEmptyVault 新建空 v2 vault。
func NewEmptyVault() *Vault {
	return &Vault{SchemaVersion: CurrentSchema, Items: []PasswordItem{}, OpLog: []Operation{}}
}

// SaveVault 加密保存 vault。
// k 为 v2 时写出「密钥槽 + DEK 加密正文」；仍是 v1 时沿用原格式（未升级的存量库）。
func SaveVault(path string, k *VaultKey, vault *Vault) error {
	if k == nil || len(k.DEK) == 0 {
		return fmt.Errorf("密码库未解锁，无法保存")
	}
	vault.SchemaVersion = CurrentSchema
	data, err := json.Marshal(vault)
	if err != nil {
		return err
	}
	out, err := k.Seal(data)
	if err != nil {
		return err
	}
	// 先写临时文件再原子替换：中途断电不会留下半截密码库。
	// 临时名带 pid：GUI 与服务模式可能同时解锁同一份库，共用 .tmp 会互相踩。
	tmp := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	if err := os.WriteFile(tmp, out, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// OpenVaultData 用主密码打开一份文件，返回密钥与明文库（v1 会标记为待升级）。
func OpenVaultData(blob []byte, password string) (*VaultKey, *Vault, error) {
	k, err := OpenVaultKey(blob, password)
	if err != nil {
		return nil, nil, err
	}
	v, err := VaultFromKey(k, blob)
	if err != nil {
		return nil, nil, err
	}
	return k, v, nil
}

// VaultFromKey 用已知密钥解开正文并解析。
func VaultFromKey(k *VaultKey, blob []byte) (*Vault, error) {
	plaintext, err := k.Unseal(blob)
	if err != nil {
		return nil, err
	}
	vault, err := unmarshalInner(plaintext)
	if err != nil {
		return nil, err
	}
	normalizePasskeyType(vault)
	if vault.SchemaVersion == 0 {
		migrateV1ToV2(vault)
	}
	if vault.SchemaVersion > CurrentSchema {
		return nil, fmt.Errorf("vault 数据版本 v%d 高于当前客户端 v%d，请升级后重试", vault.SchemaVersion, CurrentSchema)
	}
	vault.SchemaVersion = CurrentSchema
	EnsureItemMeta(vault)
	normalizeLegacyPhantoms(vault, nowMs())
	// 同 ID 的多条（v1 DeletedIDs 重复留下的）收敛成一条：ID 重复会让界面列表 key 冲突、
	// 同步按 ID 合并时来回打架。放在补齐元数据之后，才能按 FieldTs 做字段级合并。
	dedupeItemIDs(vault)
	return vault, nil
}

// LoadVault 从文件加载并解密；自动识别 legacy/v1/v2 并迁移到 v2 内存形态。
func LoadVault(path string, key []byte) (*Vault, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewEmptyVault(), nil
		}
		return nil, err
	}
	return LoadVaultFromData(blob, key)
}

// LoadVaultFromData 从字节解密加载（云端同步共用同一兼容路径）。
// key 语义是「数据密钥」：v2 文件即 DEK，v1 文件即密码派生的密钥。
func LoadVaultFromData(blob []byte, key []byte) (*Vault, error) {
	return VaultFromKey(&VaultKey{DEK: key, Salt: LegacySalt}, blob)
}

// DeriveKeyForBlob 按文件实际盐派生密钥（新文件读头，legacy 用固定盐）。
func DeriveKeyForBlob(blob []byte, password string) ([]byte, error) {
	salt, err := SaltFromBlob(blob)
	if err != nil {
		return nil, err
	}
	return DeriveKey(password, salt), nil
}

// PeekFileSchema 不解密读 schema（头 + 体尝试），用于诊断展示。
func PeekFileSchema(blob []byte) (headerSchema int, innerSchema int) {
	if h, _, err := PeekEnvelopeHeader(blob); err == nil && h != nil {
		headerSchema = h.Schema
	}
	return headerSchema, 0
}

func unmarshalInner(data []byte) (*Vault, error) {
	var vault Vault
	if err := json.Unmarshal(data, &vault); err != nil {
		return nil, err
	}
	if vault.Items == nil {
		vault.Items = []PasswordItem{}
	}
	if vault.OpLog == nil {
		vault.OpLog = []Operation{}
	}
	return &vault, nil
}

func normalizePasskeyType(vault *Vault) {
	for i := range vault.Items {
		if vault.Items[i].Passkey != nil && vault.Items[i].Type != "passkey" {
			vault.Items[i].Type = "passkey"
		}
	}
}
