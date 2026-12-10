package core

import (
	"encoding/json"
	"sort"
	"strings"
)

// Tracked field names for diff / history / field-level merge.
// password 与 totpSecret 是核心保护字段，其余字段同样全量版本化。
const (
	FieldPassword   = "password"
	FieldTOTPSecret = "totpSecret"
	FieldUsername   = "username"
	FieldURL        = "url"
	FieldTitle      = "title"
	FieldNotes      = "notes"
	FieldIsFavorite = "isFavorite"
	FieldTags       = "tags"
	FieldType       = "type"
	FieldPasskey    = "passkey"
)

// Op types recorded in Vault.OpLog.
const (
	OpCreate   = "create"
	OpUpdate   = "update"
	OpDelete   = "delete"
	OpRestore  = "restore"
	OpRollback = "rollback"
	OpImport   = "import"
	OpMigrate  = "migrate"
	OpMerge    = "merge"
	OpPurge    = "purge"
)

// Mutation sources.
const (
	SourceUI        = "ui"
	SourceExtension = "extension"
	SourceImport    = "import"
	SourceSync      = "sync"
	SourceRollback  = "rollback"
	SourceWebAuthn  = "webauthn"
	SourceMigrate   = "migrate"
)

// SnapshotInterval 每 N 个版本附带一次全量快照，加速重放。
const SnapshotInterval = 20

// FieldDiff 单字段变更。Old 为 nil 表示创建时无旧值。
type FieldDiff struct {
	Field string  `json:"f"`
	Old   *string `json:"o,omitempty"`
	New   *string `json:"n,omitempty"`
}

// ItemSnapshot 条目数据拍平快照（不含版本元数据，避免递归）。
type ItemSnapshot struct {
	Type       string       `json:"type,omitempty"`
	Title      string       `json:"title,omitempty"`
	Username   string       `json:"username,omitempty"`
	Password   string       `json:"password,omitempty"`
	URL        string       `json:"url,omitempty"`
	Notes      string       `json:"notes,omitempty"`
	IsFavorite bool         `json:"isFavorite,omitempty"`
	TOTPSecret string       `json:"totpSecret,omitempty"`
	Tags       []string     `json:"tags,omitempty"`
	Passkey    *PasskeyData `json:"passkey,omitempty"`
}

// ItemVersion 条目的一次变更版本。无限保留，不截断。
type ItemVersion struct {
	VerID    string        `json:"vid"`
	Ver      int64         `json:"v"`
	Ts       int64         `json:"ts"`
	Source   string        `json:"src,omitempty"`
	Device   string        `json:"dev,omitempty"`
	Note     string        `json:"note,omitempty"`
	Diffs    []FieldDiff   `json:"diffs,omitempty"`
	Snapshot *ItemSnapshot `json:"snap,omitempty"`
}

// Operation 跨条目的操作日志，用于审计与重放。单文件存于 Vault.OpLog，无限保留。
type Operation struct {
	OpID        string      `json:"opId"`
	Ts          int64       `json:"ts"`
	Device      string      `json:"dev,omitempty"`
	Source      string      `json:"src,omitempty"`
	Op          string      `json:"op"`
	ItemID      string      `json:"itemId"`
	IdentityKey string      `json:"identityKey,omitempty"`
	Diffs       []FieldDiff `json:"diffs,omitempty"`
	Note        string      `json:"note,omitempty"`
}

func strPtr(s string) *string {
	v := s
	return &v
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func passkeyToString(p *PasskeyData) string {
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}

func passkeyFromString(s string) *PasskeyData {
	if s == "" {
		return nil
	}
	var p PasskeyData
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return nil
	}
	return &p
}

func tagsToString(tags []string) string {
	return strings.Join(tags, ",")
}

func tagsFromString(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func boolToString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// snapshotOf 拍平条目当前数据。
func snapshotOf(it *PasswordItem) *ItemSnapshot {
	tags := append([]string(nil), it.Tags...)
	var pk *PasskeyData
	if it.Passkey != nil {
		cp := *it.Passkey
		pk = &cp
	}
	return &ItemSnapshot{
		Type: it.Type, Title: it.Title, Username: it.Username,
		Password: it.Password, URL: it.URL, Notes: it.Notes,
		IsFavorite: it.IsFavorite, TOTPSecret: it.TOTPSecret,
		Tags: tags, Passkey: pk,
	}
}

// applySnapshotTo 把快照写回条目数据字段（不碰版本元数据）。
func applySnapshotTo(it *PasswordItem, snap *ItemSnapshot) {
	it.Type = snap.Type
	it.Title = snap.Title
	it.Username = snap.Username
	it.Password = snap.Password
	it.URL = snap.URL
	it.Notes = snap.Notes
	it.IsFavorite = snap.IsFavorite
	it.TOTPSecret = snap.TOTPSecret
	it.Tags = append([]string(nil), snap.Tags...)
	if snap.Passkey != nil {
		cp := *snap.Passkey
		it.Passkey = &cp
	} else {
		it.Passkey = nil
	}
}

// diffSnapshots 计算两个快照间的字段差异（用于更新/恢复/合并）。
func diffSnapshots(old, new *ItemSnapshot) []FieldDiff {
	var diffs []FieldDiff
	add := func(field, o, n string) {
		if o != n {
			diffs = append(diffs, FieldDiff{Field: field, Old: strPtr(o), New: strPtr(n)})
		}
	}
	add(FieldType, old.Type, new.Type)
	add(FieldTitle, old.Title, new.Title)
	add(FieldUsername, old.Username, new.Username)
	add(FieldPassword, old.Password, new.Password)
	add(FieldURL, old.URL, new.URL)
	add(FieldNotes, old.Notes, new.Notes)
	add(FieldIsFavorite, boolToString(old.IsFavorite), boolToString(new.IsFavorite))
	add(FieldTOTPSecret, old.TOTPSecret, new.TOTPSecret)
	add(FieldTags, tagsToString(old.Tags), tagsToString(new.Tags))
	add(FieldPasskey, passkeyToString(old.Passkey), passkeyToString(new.Passkey))
	return diffs
}

// applyDiffsTo 把一组 diff 应用到条目上。
func applyDiffsTo(it *PasswordItem, diffs []FieldDiff) {
	for _, d := range diffs {
		v := strVal(d.New)
		switch d.Field {
		case FieldType:
			it.Type = v
		case FieldTitle:
			it.Title = v
		case FieldUsername:
			it.Username = v
		case FieldPassword:
			it.Password = v
		case FieldURL:
			it.URL = v
		case FieldNotes:
			it.Notes = v
		case FieldIsFavorite:
			it.IsFavorite = (v == "true")
		case FieldTOTPSecret:
			it.TOTPSecret = v
		case FieldTags:
			it.Tags = tagsFromString(v)
		case FieldPasskey:
			it.Passkey = passkeyFromString(v)
		}
	}
}

// ReplayTo 重放条目历史到指定版本号，返回该版本的数据快照。
// 排序按 (Ts, Ver, VerID) 确定，保证多端一致。
func ReplayTo(it *PasswordItem, targetVer int64) *ItemSnapshot {
	vers := append([]ItemVersion(nil), it.Versions...)
	sort.Slice(vers, func(i, j int) bool {
		if vers[i].Ts != vers[j].Ts {
			return vers[i].Ts < vers[j].Ts
		}
		if vers[i].Ver != vers[j].Ver {
			return vers[i].Ver < vers[j].Ver
		}
		return vers[i].VerID < vers[j].VerID
	})
	// 找目标版本及之前最近的快照作为起点。
	start := -1
	cur := &ItemSnapshot{}
	for i, v := range vers {
		if v.Ver > targetVer {
			break
		}
		if v.Snapshot != nil {
			start = i
			cp := *v.Snapshot
			cp.Tags = append([]string(nil), v.Snapshot.Tags...)
			if v.Snapshot.Passkey != nil {
				pk := *v.Snapshot.Passkey
				cp.Passkey = &pk
			}
			cur = &cp
		}
	}
	blank := &ItemSnapshot{}
	for i := start + 1; i < len(vers); i++ {
		v := vers[i]
		if v.Ver > targetVer {
			break
		}
		// 创建版本的 diff 以空为基准（Old 全空），直接应用 New 即可；
		// 但迁移版本的 Diffs 为空且无快照时跳过（快照本身即起点）。
		if len(v.Diffs) == 0 && v.Snapshot != nil {
			continue
		}
		if start == -1 && len(v.Diffs) > 0 {
			// 无快照起点：diff 的 New 即为准（创建语义），先确保从空开始。
			_ = blank
		}
		tmp := &PasswordItem{}
		applySnapshotTo(tmp, cur)
		applyDiffsTo(tmp, v.Diffs)
		cur = snapshotOf(tmp)
	}
	return cur
}

// fieldValueOf 取条目某字段的字符串值（合并用）。
func fieldValueOf(it *PasswordItem, field string) string {
	switch field {
	case FieldType:
		return it.Type
	case FieldTitle:
		return it.Title
	case FieldUsername:
		return it.Username
	case FieldPassword:
		return it.Password
	case FieldURL:
		return it.URL
	case FieldNotes:
		return it.Notes
	case FieldIsFavorite:
		return boolToString(it.IsFavorite)
	case FieldTOTPSecret:
		return it.TOTPSecret
	case FieldTags:
		return tagsToString(it.Tags)
	case FieldPasskey:
		return passkeyToString(it.Passkey)
	}
	return ""
}

// setFieldValue 设置条目某字段的字符串值（合并用）。
func setFieldValue(it *PasswordItem, field, v string) {
	switch field {
	case FieldType:
		it.Type = v
	case FieldTitle:
		it.Title = v
	case FieldUsername:
		it.Username = v
	case FieldPassword:
		it.Password = v
	case FieldURL:
		it.URL = v
	case FieldNotes:
		it.Notes = v
	case FieldIsFavorite:
		it.IsFavorite = (v == "true")
	case FieldTOTPSecret:
		it.TOTPSecret = v
	case FieldTags:
		it.Tags = tagsFromString(v)
	case FieldPasskey:
		it.Passkey = passkeyFromString(v)
	}
}

// TrackedFields 所有参与字段级合并的字段。
var TrackedFields = []string{
	FieldType, FieldTitle, FieldUsername, FieldPassword, FieldURL,
	FieldNotes, FieldIsFavorite, FieldTOTPSecret, FieldTags, FieldPasskey,
}
