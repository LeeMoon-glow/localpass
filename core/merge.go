package core

import (
	"sort"

	"github.com/google/uuid"
)

// MergeVaults 字段级合并 + 历史并集（单文件 v2）。
//
//   - 同 ID：Versions 按 VerID 并集；当前值按 FieldTs 逐字段取新（password/totp 各自独立，不互相覆盖）；
//     历史永不丢；删除墓碑仅当 DeletedAt 晚于对方所有字段改动时才生效，否则复活（删改冲突不丢数据）。
//   - 若合并结果与两侧当前值都不同（真正的字段组合），追加一条合并版本 + OpMerge，使合并在历史中可查；
//     两侧已一致时不追加，保证重复同步幂等、无限增长。
//   - 不同 ID：直接并集（含墓碑行，保证删除可传播、可恢复）。
//   - OpLog 按 OpID 并集去重，按 (Ts, OpID) 排序，保证幂等与确定性。
func MergeVaults(local, remote *Vault, device string, now int64) *Vault {
	if local == nil {
		local = NewEmptyVault()
	}
	if remote == nil {
		remote = NewEmptyVault()
	}
	EnsureItemMeta(local)
	EnsureItemMeta(remote)

	merged := &Vault{
		SchemaVersion: CurrentSchema,
		Items:         make([]PasswordItem, 0, len(local.Items)+len(remote.Items)),
		OpLog:         mergeOpLogs(local.OpLog, remote.OpLog),
	}

	remoteByID := make(map[string]*PasswordItem, len(remote.Items))
	for i := range remote.Items {
		remoteByID[remote.Items[i].ID] = &remote.Items[i]
	}
	seen := make(map[string]bool, len(local.Items)+len(remote.Items))

	for i := range local.Items {
		l := local.Items[i]
		if r, ok := remoteByID[l.ID]; ok {
			merged.Items = append(merged.Items, mergeItemTraced(l, *r, device, now, &merged.OpLog))
		} else {
			merged.Items = append(merged.Items, l)
		}
		seen[l.ID] = true
	}
	for i := range remote.Items {
		if !seen[remote.Items[i].ID] {
			merged.Items = append(merged.Items, remote.Items[i])
		}
	}

	// 「已清除」标记取并集：物理删除没有墓碑可传播，靠这张表在合并时拦住
	// 「云端旧副本把已彻底删除的条目带回来」（清理占位记录反复失败就是这个原因）。
	merged.PurgedIDs = mergePurgedIDs(local.PurgedIDs, remote.PurgedIDs)
	if len(merged.PurgedIDs) > 0 {
		kept := merged.Items[:0]
		for _, it := range merged.Items {
			if purgedBlocks(merged.PurgedIDs, it) {
				continue // 已彻底删除，且清除后没有新改动 → 不复活
			}
			delete(merged.PurgedIDs, it.ID)
			kept = append(kept, it)
		}
		merged.Items = kept
	}

	// 本地或云端自身带重复 ID 时（v1 DeletedIDs 重复留下的），上面的并集会原样带进来。
	// 收敛掉，否则重复会顺着同步通道在设备间来回传播，也会让界面列表 key 冲突。
	dedupeItemIDs(merged)

	sort.Slice(merged.Items, func(i, j int) bool { return merged.Items[i].ID < merged.Items[j].ID })
	return merged
}

// mergeItemTraced 同 ID 合并，并在产生新字段组合时留下版本 + OpLog 痕迹。
func mergeItemTraced(l, r PasswordItem, device string, now int64, oplog *[]Operation) PasswordItem {
	out := mergeItem(l, r)
	if snapshotsEqual(snapshotOf(&out), snapshotOf(&l)) || snapshotsEqual(snapshotOf(&out), snapshotOf(&r)) {
		return out // 结果与某一侧完全一致：无新信息，不留痕（重复同步幂等）
	}
	diffs := diffSnapshots(snapshotOf(&l), snapshotOf(&out))
	out.Version++
	// 注意：FieldTs 保持 mergeItem 算出的逐字段最大来源时间，不 memset 为 now——
	// 否则会把“合并动作时间”伪装成“字段修改时间”，导致第三方更新的中间改动在下次合并中被错误压制。
	snap := snapshotOf(&out)
	out.Versions = append(out.Versions, ItemVersion{
		VerID: uuid.New().String(), Ver: out.Version, Ts: now,
		Source: SourceSync, Device: device, Diffs: diffs, Snapshot: snap,
		Note: "多端合并",
	})
	*oplog = append(*oplog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: SourceSync,
		Op: OpMerge, ItemID: out.ID, IdentityKey: out.IdentityKey, Diffs: diffs, Note: "多端合并",
	})
	// OpLog 追加后保持有序（幂等排序）。
	sort.Slice(*oplog, func(i, j int) bool {
		if (*oplog)[i].Ts != (*oplog)[j].Ts {
			return (*oplog)[i].Ts < (*oplog)[j].Ts
		}
		return (*oplog)[i].OpID < (*oplog)[j].OpID
	})
	return out
}

func snapshotsEqual(a, b *ItemSnapshot) bool {
	return len(diffSnapshots(a, b)) == 0
}

// mergeItem 同 ID 条目的字段级合并。
func mergeItem(l, r PasswordItem) PasswordItem {
	out := l
	out.Versions = unionVersions(l.Versions, r.Versions)

	// FieldTs 取 max，当前值取 Ts 更大一方；持平取字典序较大值——
	// 对称确定性 tie-break，保证 A 合并 B 与 B 合并 A 收敛到同一结果。
	if out.FieldTs == nil {
		out.FieldTs = map[string]int64{}
	}
	for _, f := range TrackedFields {
		lts := fieldTsOf(l, f)
		rts := fieldTsOf(r, f)
		lv := fieldValueOf(&l, f)
		rv := fieldValueOf(&r, f)
		switch {
		case rts > lts:
			setFieldValue(&out, f, rv)
			out.FieldTs[f] = rts
		case lts > rts:
			setFieldValue(&out, f, lv)
			out.FieldTs[f] = lts
		default:
			if rv > lv {
				setFieldValue(&out, f, rv)
			} else {
				setFieldValue(&out, f, lv)
			}
			out.FieldTs[f] = lts
		}
	}

	// 非跟踪字段：收藏/标题等已在 TrackedFields 内；UpdatedAt/IdentityKey 取新。
	if r.UpdatedAt > out.UpdatedAt {
		out.UpdatedAt = r.UpdatedAt
	}
	if out.IdentityKey == "" {
		out.IdentityKey = IdentityKey(out.Type, out.URL, out.Username)
	}
	if out.Version < l.Version {
		out.Version = l.Version
	}
	if out.Version < r.Version {
		out.Version = r.Version
	}

	// 删除语义：墓碑仅当它晚于另一方所有字段改动时生效。
	out.DeletedAt = mergeDeletedAt(l, r)
	return out
}

// mergeDeletedAt 合并删除状态。任一方未删除 → 比较删除时间与另一方最新字段时间。
func mergeDeletedAt(l, r PasswordItem) *int64 {
	// 幽灵墓碑（v1 DeletedIDs 的占位记录，没有任何数据）永远按删除处理：
	// 它没有内容可「复活」，合并成存活条目只会在「全部项目」里多出一行空数据。
	if IsLegacyPhantom(l) || IsLegacyPhantom(r) {
		if l.DeletedAt != nil {
			v := *l.DeletedAt
			return &v
		}
		if r.DeletedAt != nil {
			v := *r.DeletedAt
			return &v
		}
		ts := nowMs()
		return &ts
	}
	switch {
	case l.DeletedAt == nil && r.DeletedAt == nil:
		return nil
	case l.DeletedAt != nil && r.DeletedAt == nil:
		if *l.DeletedAt > maxFieldTs(r) {
			v := *l.DeletedAt
			return &v
		}
		return nil // 对方在删除之后还有改动 → 复活
	case l.DeletedAt == nil && r.DeletedAt != nil:
		if *r.DeletedAt > maxFieldTs(l) {
			v := *r.DeletedAt
			return &v
		}
		return nil
	default:
		// 双方都删：取更晚者（内容快照已在 Versions 中保留）。
		if *r.DeletedAt != 0 && *l.DeletedAt != 0 {
			if *r.DeletedAt > *l.DeletedAt {
				v := *r.DeletedAt
				return &v
			}
		}
		v := *l.DeletedAt
		return &v
	}
}

func maxFieldTs(it PasswordItem) int64 {
	var m int64
	for _, ts := range it.FieldTs {
		if ts > m {
			m = ts
		}
	}
	if it.UpdatedAt > m {
		m = it.UpdatedAt
	}
	return m
}

func fieldTsOf(it PasswordItem, f string) int64 {
	if it.FieldTs != nil {
		if ts, ok := it.FieldTs[f]; ok {
			return ts
		}
	}
	return it.UpdatedAt
}

// unionVersions 按 VerID 去重并集，按 (Ts, Ver, VerID) 稳定排序。
func unionVersions(a, b []ItemVersion) []ItemVersion {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]ItemVersion, 0, len(a)+len(b))
	for _, v := range a {
		if v.VerID == "" || !seen[v.VerID] {
			seen[v.VerID] = true
			out = append(out, v)
		}
	}
	for _, v := range b {
		if v.VerID == "" || !seen[v.VerID] {
			seen[v.VerID] = true
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ts != out[j].Ts {
			return out[i].Ts < out[j].Ts
		}
		if out[i].Ver != out[j].Ver {
			return out[i].Ver < out[j].Ver
		}
		return out[i].VerID < out[j].VerID
	})
	return out
}

func mergeOpLogs(a, b []Operation) []Operation {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]Operation, 0, len(a)+len(b))
	for _, op := range a {
		if op.OpID == "" || !seen[op.OpID] {
			seen[op.OpID] = true
			out = append(out, op)
		}
	}
	for _, op := range b {
		if op.OpID == "" || !seen[op.OpID] {
			seen[op.OpID] = true
			out = append(out, op)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ts != out[j].Ts {
			return out[i].Ts < out[j].Ts
		}
		return out[i].OpID < out[j].OpID
	})
	return out
}
