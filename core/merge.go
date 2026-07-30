package core

func MergeVaults(local, remote *Vault) *Vault {
	merged := &Vault{
		Items:      make([]PasswordItem, 0),
		DeletedIDs: make([]string, 0),
	}

	deletedSet := make(map[string]bool)
	for _, id := range local.DeletedIDs {
		deletedSet[id] = true
	}
	for _, id := range remote.DeletedIDs {
		deletedSet[id] = true
	}
	
	// Keep DeletedIDs small by keeping only recent ones, or just all of them since UUIDs are tiny
	// But let's only keep the latest 5000 to prevent infinite growth
	const maxDeleted = 5000
	for id := range deletedSet {
		merged.DeletedIDs = append(merged.DeletedIDs, id)
	}
	if len(merged.DeletedIDs) > maxDeleted {
		merged.DeletedIDs = merged.DeletedIDs[len(merged.DeletedIDs)-maxDeleted:]
	}

	itemsMap := make(map[string]PasswordItem)
	for _, item := range local.Items {
		if !deletedSet[item.ID] {
			itemsMap[item.ID] = item
		}
	}

	for _, remoteItem := range remote.Items {
		if deletedSet[remoteItem.ID] {
			continue
		}
		if localItem, exists := itemsMap[remoteItem.ID]; exists {
			// Merge item based on UpdatedAt timestamp
			if remoteItem.UpdatedAt > localItem.UpdatedAt {
				itemsMap[remoteItem.ID] = remoteItem
			}
		} else {
			itemsMap[remoteItem.ID] = remoteItem
		}
	}

	for _, item := range itemsMap {
		merged.Items = append(merged.Items, item)
	}

	return merged
}
