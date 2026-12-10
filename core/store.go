package core

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Store 统一写入漏斗：所有增删改（UI/扩展/导入/同步/恢复）必须经由本文件的 Apply* 方法，
// 保证每次 password / totpSecret 等字段变更都留下版本 + OpLog，可重放恢复。

func nowMs() int64 { return time.Now().UnixMilli() }

// FindItem 按 ID 查找（含墓碑），返回指针用于原地修改。
func (v *Vault) FindItem(id string) *PasswordItem {
	for i := range v.Items {
		if v.Items[i].ID == id {
			return &v.Items[i]
		}
	}
	return nil
}

// FindMergeCandidate 同平台同账号判重：同 IdentityKey 的非删除条目（password/passkey）。
// 返回 nil 表示无碰撞，可新建。
func (v *Vault) FindMergeCandidate(identityKey string) *PasswordItem {
	if identityKey == "" {
		return nil
	}
	for i := range v.Items {
		it := &v.Items[i]
		if it.IsDeleted() {
			continue
		}
		if it.IdentityKey == identityKey && it.IdentityKey != "" {
			return it
		}
		// 兜底：老数据 IdentityKey 为空时按归一化 host+user 实时比对。
		if it.IdentityKey == "" && IdentityKey(it.Type, it.URL, it.Username) == identityKey {
			return it
		}
	}
	return nil
}

// FindDeletedCandidate 在墓碑里找同平台同账号的条目（取最近删除的那条）。
//
// 用途：删除之后再次保存同一份凭据（浏览器扩展自动保存、CSV 导入）时，
// 应当复活这条旧记录，而不是新建一条。否则回收站里留着旧墓碑、全部项目里
// 又冒出一条新的同名条目，用户看到的就是「已经删掉的东西还在全部项目里」。
func (v *Vault) FindDeletedCandidate(identityKey string) *PasswordItem {
	if identityKey == "" {
		return nil
	}
	var best *PasswordItem
	for i := range v.Items {
		it := &v.Items[i]
		if !it.IsDeleted() {
			continue
		}
		match := it.IdentityKey == identityKey
		// 兜底：老数据 IdentityKey 为空时按归一化 host+user 实时比对。
		if !match && it.IdentityKey == "" {
			match = IdentityKey(it.Type, it.URL, it.Username) == identityKey
		}
		if !match {
			continue
		}
		if best == nil || deletedAtOf(*it) > deletedAtOf(*best) {
			best = it
		}
	}
	return best
}

// deletedAtOf 墓碑删除时间；非墓碑返回 0。
func deletedAtOf(it PasswordItem) int64 {
	if it.DeletedAt == nil {
		return 0
	}
	return *it.DeletedAt
}

// VisibleItems 未删除条目（列表/导出/扩展取数用）。
func (v *Vault) VisibleItems() []PasswordItem {
	out := make([]PasswordItem, 0, len(v.Items))
	for _, it := range v.Items {
		if !it.IsDeleted() {
			out = append(out, it)
		}
	}
	return out
}

// DeletedItems 墓碑条目（可恢复列表用，含最后数据快照）。
func (v *Vault) DeletedItems() []PasswordItem {
	var out []PasswordItem
	for _, it := range v.Items {
		if it.IsDeleted() {
			out = append(out, it)
		}
	}
	return out
}

// ApplyCreate 新建条目。调用方需先用 FindMergeCandidate 判重。
func (v *Vault) ApplyCreate(item PasswordItem, source, device string, now int64) *PasswordItem {
	if now == 0 {
		now = nowMs()
	}
	if item.ID == "" {
		item.ID = uuid.New().String()
	}
	if item.IdentityKey == "" {
		item.IdentityKey = IdentityKey(item.Type, item.URL, item.Username)
	}
	if item.CreatedAt == 0 {
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	item.Version = 1
	item.DeletedAt = nil
	item.FieldTs = map[string]int64{}
	for _, f := range TrackedFields {
		item.FieldTs[f] = now
	}
	snap := snapshotOf(&item)
	// 创建 diff：Old 全空 → New 全值，便于从零重放。
	var diffs []FieldDiff
	empty := &ItemSnapshot{}
	for _, d := range diffSnapshots(empty, snap) {
		d.Old = nil // 创建语义：无旧值
		diffs = append(diffs, d)
	}
	item.Versions = []ItemVersion{{
		VerID: uuid.New().String(), Ver: 1, Ts: now,
		Source: source, Device: device, Diffs: diffs, Snapshot: snap,
	}}
	// v1 History 镜像已废弃，不再写入。
	item.History = nil
	v.Items = append(v.Items, item)
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: source,
		Op: OpCreate, ItemID: item.ID, IdentityKey: item.IdentityKey, Diffs: diffs,
	})
	return &v.Items[len(v.Items)-1]
}

// ApplyUpdate 更新条目数据字段。next 仅数据字段有效（ID/版本元数据忽略）。
// 无字段差异返回 diffs=nil（no-op，不写版本）。
func (v *Vault) ApplyUpdate(id string, next PasswordItem, source, device string, now int64) ([]FieldDiff, error) {
	if now == 0 {
		now = nowMs()
	}
	it := v.FindItem(id)
	if it == nil {
		return nil, errors.New("password not found")
	}
	if it.IsDeleted() {
		return nil, errors.New("条目已删除，请先恢复后再编辑")
	}
	oldSnap := snapshotOf(it)
	newItem := next
	newSnap := snapshotOf(&newItem)
	diffs := diffSnapshots(oldSnap, newSnap)
	if len(diffs) == 0 {
		return nil, nil
	}
	applySnapshotTo(it, newSnap)
	if it.IdentityKey == "" {
		it.IdentityKey = IdentityKey(it.Type, it.URL, it.Username)
	} else {
		// host/username 变更 → 身份键跟随更新（判重依据）。
		if it.Type == "password" || it.Type == "passkey" || it.Type == "" {
			it.IdentityKey = IdentityKey(it.Type, it.URL, it.Username)
		}
	}
	it.Version++
	it.UpdatedAt = now
	if it.FieldTs == nil {
		it.FieldTs = map[string]int64{}
	}
	changed := map[string]bool{}
	for _, d := range diffs {
		changed[d.Field] = true
	}
	for f := range changed {
		it.FieldTs[f] = now
	}
	var snap *ItemSnapshot
	if it.Version%SnapshotInterval == 0 {
		snap = snapshotOf(it)
	}
	it.Versions = append(it.Versions, ItemVersion{
		VerID: uuid.New().String(), Ver: it.Version, Ts: now,
		Source: source, Device: device, Diffs: diffs, Snapshot: snap,
	})
	op := OpUpdate
	if source == SourceImport {
		op = OpImport
	}
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: source,
		Op: op, ItemID: it.ID, IdentityKey: it.IdentityKey, Diffs: diffs,
	})
	return diffs, nil
}

// ApplyDelete 软删除（墓碑 + 快照），靠回放恢复，不物理删除。
func (v *Vault) ApplyDelete(id, source, device string, now int64) error {
	if now == 0 {
		now = nowMs()
	}
	it := v.FindItem(id)
	if it == nil {
		return errors.New("password not found")
	}
	if it.IsDeleted() {
		return errors.New("条目已删除")
	}
	snap := snapshotOf(it)
	ts := now
	it.DeletedAt = &ts
	it.Version++
	it.UpdatedAt = now
	it.Versions = append(it.Versions, ItemVersion{
		VerID: uuid.New().String(), Ver: it.Version, Ts: now,
		Source: source, Device: device, Snapshot: snap, Note: "删除（墓碑，可回放恢复）",
	})
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: source,
		Op: OpDelete, ItemID: it.ID, IdentityKey: it.IdentityKey, Note: "删除（墓碑）",
	})
	return nil
}

// ApplyPurge 物理擦除（含全部历史），仅用于用户明确的彻底清除。常规删除请用 ApplyDelete。
func (v *Vault) ApplyPurge(id, source, device string, now int64) error {
	if now == 0 {
		now = nowMs()
	}
	idx := -1
	for i := range v.Items {
		if v.Items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("password not found")
	}
	key := v.Items[idx].IdentityKey
	v.Items = append(v.Items[:idx], v.Items[idx+1:]...)
	// 留一条「已清除」标记：否则云端那份旧副本会在下次合并时把这条带回来。
	v.recordPurge(id, now)
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: source,
		Op: OpPurge, ItemID: id, IdentityKey: key, Note: "彻底清除（含历史）",
	})
	return nil
}

// PurgeLegacyPhantoms 一次性清掉 v1 DeletedIDs 迁移出来的「占位墓碑」。
//
// 这类条目（见 IsLegacyPhantom）没有任何内容可恢复，留在回收站里只能一条条手动「彻底删除」，
// 所以提供一个批量入口：物理擦除全部命中项，返回清掉的条数。与 ApplyPurge 一样留 purge 操作日志。
func (v *Vault) PurgeLegacyPhantoms(source, device string, now int64) int {
	if now == 0 {
		now = nowMs()
	}
	kept := make([]PasswordItem, 0, len(v.Items))
	removed := 0
	for _, it := range v.Items {
		if !IsLegacyPhantom(it) {
			kept = append(kept, it)
			continue
		}
		removed++
		// 同样留「已清除」标记：占位记录清掉后，云端旧副本不能在合并时把它带回来。
		v.recordPurge(it.ID, now)
		v.OpLog = append(v.OpLog, Operation{
			OpID: uuid.New().String(), Ts: now, Device: device, Source: source,
			Op: OpPurge, ItemID: it.ID, IdentityKey: it.IdentityKey,
			Note: "清理旧版本占位记录（v1 迁移，无内容可恢复）",
		})
	}
	if removed == 0 {
		return 0
	}
	v.Items = kept
	return removed
}

// checkRestoreCollision 恢复（墓碑复活/回放复活）前检查：若已存在同 IdentityKey
// 的存活条目（不同 ID），直接复活会造成“同平台同账号”重复，须先处理。
func (v *Vault) checkRestoreCollision(it *PasswordItem) error {
	if it.IdentityKey == "" {
		return nil
	}
	if c := v.FindMergeCandidate(it.IdentityKey); c != nil && c.ID != it.ID {
		return fmt.Errorf("已存在同平台同账号的条目（%s），请先合并或删除重复项后再恢复", c.Title)
	}
	return nil
}

// RestoreDeleted 恢复墓碑条目（追加新版本，不改写历史）。
func (v *Vault) RestoreDeleted(id, source, device string, now int64) error {
	if now == 0 {
		now = nowMs()
	}
	it := v.FindItem(id)
	if it == nil {
		return errors.New("password not found")
	}
	if !it.IsDeleted() {
		return errors.New("条目未删除，无需恢复")
	}
	// 幽灵墓碑（v1 迁移占位）没有任何数据可恢复，恢复出来只会是「全部项目」里的一行空条目。
	if IsLegacyPhantom(*it) {
		return errors.New("这是旧版本删除记录留下的占位条目，没有可恢复的内容")
	}
	if err := v.checkRestoreCollision(it); err != nil {
		return err
	}
	it.DeletedAt = nil
	it.Version++
	it.UpdatedAt = now
	it.Versions = append(it.Versions, ItemVersion{
		VerID: uuid.New().String(), Ver: it.Version, Ts: now,
		Source: firstNonEmpty(source, SourceRollback), Device: device, Note: "恢复已删除条目",
		Snapshot: snapshotOf(it),
	})
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: firstNonEmpty(source, SourceRollback),
		Op: OpRestore, ItemID: it.ID, IdentityKey: it.IdentityKey, Note: "恢复已删除条目",
	})
	return nil
}

// RestoreVersion 回放到指定版本：以目标快照为基准生成新版本（追加，不改写历史）。
// 误操作覆盖/删除后，用此方法一键找回 password / totpSecret。
func (v *Vault) RestoreVersion(id string, targetVer int64, source, device string, now int64) error {
	if now == 0 {
		now = nowMs()
	}
	it := v.FindItem(id)
	if it == nil {
		return errors.New("password not found")
	}
	if len(it.Versions) == 0 {
		return errors.New("该条目无历史版本")
	}
	var found bool
	for _, ver := range it.Versions {
		if ver.Ver == targetVer {
			found = true
			break
		}
	}
	if !found {
		return errors.New("目标版本不存在")
	}
	target := ReplayTo(it, targetVer)
	curSnap := snapshotOf(it)
	diffs := diffSnapshots(curSnap, target)
	wasDeleted := it.IsDeleted()
	if wasDeleted {
		// 幽灵墓碑没有数据可回放，回放只会把它变成一行「(已删除·旧版本无快照)」。
		if IsLegacyPhantom(*it) {
			return errors.New("这是旧版本删除记录留下的占位条目，没有可恢复的内容")
		}
		// 回放即复活，同样须过碰撞检查（与 RestoreDeleted 一致）。
		if err := v.checkRestoreCollision(it); err != nil {
			return err
		}
	}
	it.DeletedAt = nil // 回放即复活
	if len(diffs) == 0 && !wasDeleted {
		return errors.New("已是该版本内容，无需恢复")
	}
	applySnapshotTo(it, target)
	it.Version++
	it.UpdatedAt = now
	if it.FieldTs == nil {
		it.FieldTs = map[string]int64{}
	}
	for _, d := range diffs {
		it.FieldTs[d.Field] = now
	}
	it.Versions = append(it.Versions, ItemVersion{
		VerID: uuid.New().String(), Ver: it.Version, Ts: now,
		Source: firstNonEmpty(source, SourceRollback), Device: device,
		Diffs: diffs, Snapshot: snapshotOf(it),
		Note: "回放到版本",
	})
	v.OpLog = append(v.OpLog, Operation{
		OpID: uuid.New().String(), Ts: now, Device: device, Source: firstNonEmpty(source, SourceRollback),
		Op: OpRollback, ItemID: it.ID, IdentityKey: it.IdentityKey, Diffs: diffs, Note: "回放到版本",
	})
	return nil
}

// GetHistory 分页取条目版本（倒序：最新在前）。offset/limit<=0 时 limit 默认为 50。
func (v *Vault) GetHistory(id string, offset, limit int) ([]ItemVersion, int, error) {
	it := v.FindItem(id)
	if it == nil {
		return nil, 0, errors.New("password not found")
	}
	vers := append([]ItemVersion(nil), it.Versions...)
	sort.Slice(vers, func(i, j int) bool {
		if vers[i].Ver != vers[j].Ver {
			return vers[i].Ver > vers[j].Ver
		}
		return vers[i].Ts > vers[j].Ts
	})
	total := len(vers)
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []ItemVersion{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return vers[offset:end], total, nil
}

// PreviewVersion 预览某版本的数据内容（不修改当前值）。
func (v *Vault) PreviewVersion(id string, targetVer int64) (*PasswordItem, error) {
	it := v.FindItem(id)
	if it == nil {
		return nil, errors.New("password not found")
	}
	snap := ReplayTo(it, targetVer)
	out := *it
	applySnapshotTo(&out, snap)
	out.Versions = nil
	return &out, nil
}

// GetOpLog 按条目/时间过滤操作日志（倒序）。itemID 为空表示全部，since>0 表示仅 Ts>=since。
func (v *Vault) GetOpLog(itemID string, since int64, limit int) []Operation {
	var out []Operation
	for _, op := range v.OpLog {
		if itemID != "" && op.ItemID != itemID {
			continue
		}
		if since > 0 && op.Ts < since {
			continue
		}
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ts != out[j].Ts {
			return out[i].Ts > out[j].Ts
		}
		return out[i].OpID > out[j].OpID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []Operation{}
	}
	return out
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
