package property

// Find finds a property by key: among the node's own parameters first,
// then inside its collections and the groups of its fixed collections.
//
// A setting n8n stores under an Options collection — Columns to Watch is one —
// is a property of its own with a loader of its own, and the editor asks for it
// by its own key. A top-level parameter of the same key wins, so naming a nested
// property can never reach for a loader a top-level one already owns.
func Find(properties []PropertyDefinition, key string) *PropertyDefinition {
	for index := range properties {
		if properties[index].Key == key {
			return &properties[index]
		}
	}
	for index := range properties {
		if found := Find(properties[index].Fields, key); found != nil {
			return found
		}
		for group := range properties[index].Groups {
			if found := Find(properties[index].Groups[group].Fields, key); found != nil {
				return found
			}
		}
	}
	return nil
}
