package core

// dedupeItemIDs 收敛「同一 ID 出现多条」的脏数据。
//
// 正常库里 ID 唯一，但 v1 的 DeletedIDs 里可能记了同一个 ID 多次，迁移会照单造出多条
// 同 ID 的占位记录。ID 重复有两处后果：
//
//  1. 界面列表按 ID 当 React key，key 冲突后 React 会丢掉对其中一行的追踪，
//     切换栏目时不卸载、把旧内容留在新列表里（「回收站的数据跑到全部项目」）；
//  2. 同步按 ID 合并时，同 ID 的两条会在本地/云端之间来回打架。
//
// 所以加载时就地按 ID 收敛成一条：内容用 mergeItem 做字段级合并（同 ID 即同一条目，
// 逐字段取较新的值），不会丢信息。返回是否发生了收敛。
func dedupeItemIDs(vault *Vault) bool {
	if vault == nil || len(vault.Items) < 2 {
		return false
	}
	seen := make(map[string]int, len(vault.Items)) // ID → 在 out 里的下标
	out := make([]PasswordItem, 0, len(vault.Items))
	changed := false

	for _, it := range vault.Items {
		if it.ID == "" {
			// 没有 ID 的条目无法判重（随后 EnsureItemMeta 会补一个），原样保留。
			out = append(out, it)
			continue
		}
		if idx, dup := seen[it.ID]; dup {
			out[idx] = mergeItem(out[idx], it)
			changed = true
			continue
		}
		seen[it.ID] = len(out)
		out = append(out, it)
	}

	if changed {
		vault.Items = out
	}
	return changed
}
