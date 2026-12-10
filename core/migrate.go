package core

import (
	"time"

	"github.com/google/uuid"
)

// LegacyTombstoneTitle 是 v1 的 DeletedIDs 迁移出来的「幽灵墓碑」标题。
//
// v1 只记录被删除条目的 ID，不保存内容，所以迁移时只能造一行占位记录。
// 这种条目没有任何可恢复的数据，绝不能被「恢复」成存活条目 —— 否则「全部项目」
// 里就会多出一行「(已删除·旧版本无快照)」。
const LegacyTombstoneTitle = "(已删除·旧版本无快照)"

// IsLegacyPhantom 判断是否为此类幽灵墓碑（标题是占位符，且确实没有任何数据）。
// 只有标题匹配还不够：万一用户真的编辑过它，就当作普通条目对待。
func IsLegacyPhantom(it PasswordItem) bool {
	if it.Title != LegacyTombstoneTitle {
		return false
	}
	return it.URL == "" && it.Username == "" && it.Password == "" &&
		it.Notes == "" && it.TOTPSecret == "" && len(it.Tags) == 0 && it.Passkey == nil
}

// migrateV1ToV2 把 v1 存量（无 schemaVersion、无 Versions、无 OpLog、删除走 DeletedIDs、
// 历史只有 History[]password）就地升级为 v2 内存形态。幂等：已是 v2 的条目跳过。
func migrateV1ToV2(vault *Vault) {
	now := time.Now().UnixMilli()
	migratedIDs := make(map[string]bool, len(vault.Items))

	for i := range vault.Items {
		it := &vault.Items[i]
		if it.ID == "" {
			it.ID = uuid.New().String()
		}
		migratedIDs[it.ID] = true
		if it.IdentityKey == "" {
			it.IdentityKey = IdentityKey(it.Type, it.URL, it.Username)
		}
		if it.CreatedAt == 0 {
			it.CreatedAt = now
		}
		if it.UpdatedAt == 0 {
			it.UpdatedAt = it.CreatedAt
		}
		if it.FieldTs == nil {
			it.FieldTs = map[string]int64{}
			for _, f := range TrackedFields {
				it.FieldTs[f] = it.UpdatedAt
			}
		}
		if it.Version == 0 {
			it.Version = 1
		}
		if len(it.Versions) > 0 {
			continue // 已是 v2 条目
		}
		// v1 History[] → password 字段版本（Old 缺失记为“迁移前值”，保证可回看）。
		snap := snapshotOf(it)
		ver := ItemVersion{
			VerID:    uuid.New().String(),
			Ver:      1,
			Ts:       it.CreatedAt,
			Source:   SourceMigrate,
			Note:     "v1 迁移基线",
			Snapshot: snap,
		}
		for _, h := range it.History {
			ts := h.Timestamp * 1000 // v1 存的是秒
			if ts <= 0 {
				ts = it.CreatedAt
			}
			ver.Diffs = append(ver.Diffs, FieldDiff{Field: FieldPassword, Old: strPtr(h.Password), New: strPtr(it.Password)})
			_ = ts
		}
		it.Versions = []ItemVersion{ver}
		// History 保留原样不再写入新版本（读取兼容），新变更只进 Versions。
	}

	// v1 DeletedIDs（无快照的墓碑）→ 墓碑行。无数据可恢复，标记 legacy。
	for _, id := range vault.DeletedIDs {
		if id == "" || migratedIDs[id] {
			continue
		}
		// 记下来：同一个 ID 在 DeletedIDs 里出现多次时只造一条占位记录。
		// 造出两条同 ID 的墓碑会让界面列表 key 冲突（React 会遗留下已删除的行）。
		migratedIDs[id] = true
		ts := now
		vault.Items = append(vault.Items, PasswordItem{
			ID:          id,
			Type:        "password",
			Title:       LegacyTombstoneTitle,
			IdentityKey: "password||",
			Version:     1,
			CreatedAt:   now,
			UpdatedAt:   now,
			DeletedAt:   &ts,
			FieldTs:     map[string]int64{},
			Versions: []ItemVersion{{
				VerID: uuid.New().String(), Ver: 1, Ts: now,
				Source: SourceMigrate, Note: "v1 DeletedIDs 迁移墓碑（无快照，不可恢复内容）",
			}},
		})
	}
	vault.DeletedIDs = nil
	vault.OpLog = append(vault.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Source: SourceMigrate, Op: OpMigrate, Note: "v1→v2 迁移",
	})
	vault.SchemaVersion = CurrentSchema
}

// EnsureItemMeta 补齐 v2 条目元数据（IdentityKey/FieldTs/Version），供合并与回放使用。
func EnsureItemMeta(vault *Vault) {
	for i := range vault.Items {
		it := &vault.Items[i]
		if it.ID == "" {
			it.ID = uuid.New().String()
		}
		if it.IdentityKey == "" {
			it.IdentityKey = IdentityKey(it.Type, it.URL, it.Username)
		}
		if it.FieldTs == nil {
			it.FieldTs = map[string]int64{}
		}
		for _, f := range TrackedFields {
			if _, ok := it.FieldTs[f]; !ok {
				it.FieldTs[f] = it.UpdatedAt
			}
		}
		if it.Version == 0 {
			it.Version = int64(len(it.Versions))
			if it.Version == 0 {
				it.Version = 1
			}
		}
	}
}

// normalizeLegacyPhantoms 把「幽灵墓碑」重新标回删除状态。
//
// 这类条目是 v1 的 DeletedIDs 迁移产物，本身没有任何数据。历史上它可能被「恢复」
// 过（旧版本允许这么做），于是变成一行存活条目，在「全部项目」里显示成
// 「(已删除·旧版本无快照)」。加载时统一纠回墓碑：它有内容就按普通条目对待
// （见 IsLegacyPhantom），没有内容就只能待在回收站。
func normalizeLegacyPhantoms(vault *Vault, now int64) bool {
	if vault == nil {
		return false
	}
	changed := false
	for i := range vault.Items {
		it := &vault.Items[i]
		if it.IsDeleted() || !IsLegacyPhantom(*it) {
			continue
		}
		ts := it.UpdatedAt
		if ts == 0 {
			ts = now
		}
		it.DeletedAt = &ts
		it.Version++
		it.Versions = append(it.Versions, ItemVersion{
			VerID: uuid.New().String(), Ver: it.Version, Ts: now,
			Source: SourceMigrate, Note: "无内容的迁移占位记录，重新标记为删除",
		})
		changed = true
	}
	return changed
}
