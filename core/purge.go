package core

import "sort"

// maxPurgedIDs 「已清除」标记的保留上限。
//
// 标记只为挡住「云端旧副本把硬删的条目带回来」，不需要永久记忆；几千条足够覆盖
// 一台设备从上次同步到现在的删除量，超了就丢最老的，不影响数据本身。
const maxPurgedIDs = 4000

// recordPurge 记下一条物理删除标记（ID → 清除时间），用于在合并时阻止复活。
func (v *Vault) recordPurge(id string, now int64) {
	if v == nil || id == "" {
		return
	}
	if v.PurgedIDs == nil {
		v.PurgedIDs = make(map[string]int64)
	}
	v.PurgedIDs[id] = now
	v.prunePurgedIDs()
}

// prunePurgedIDs 超过上限时丢弃最老的标记。
func (v *Vault) prunePurgedIDs() {
	if len(v.PurgedIDs) <= maxPurgedIDs {
		return
	}
	type item struct {
		id string
		ts int64
	}
	all := make([]item, 0, len(v.PurgedIDs))
	for id, ts := range v.PurgedIDs {
		all = append(all, item{id, ts})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].ts != all[j].ts {
			return all[i].ts < all[j].ts
		}
		return all[i].id < all[j].id
	})
	for i := 0; i < len(all)-maxPurgedIDs; i++ {
		delete(v.PurgedIDs, all[i].id)
	}
}

// purgedBlocks 该条目是否应被「已清除」标记拦住。
//
// 只有当条目仍停留在清除之前的状态时才拦：若对方在清除之后又改过它
// （maxFieldTs 晚于清除时间），说明这条 ID 又被用起来了，标记失效、条目保留。
func purgedBlocks(purged map[string]int64, it PasswordItem) bool {
	if len(purged) == 0 || it.ID == "" {
		return false
	}
	ts, ok := purged[it.ID]
	if !ok {
		return false
	}
	return maxFieldTs(it) <= ts
}

// mergePurgedIDs 取两份「已清除」标记的并集，同 ID 取较晚的清除时间。
func mergePurgedIDs(a, b map[string]int64) map[string]int64 {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make(map[string]int64, len(a)+len(b))
	for id, ts := range a {
		out[id] = ts
	}
	for id, ts := range b {
		if prev, ok := out[id]; !ok || ts > prev {
			out[id] = ts
		}
	}
	return out
}
