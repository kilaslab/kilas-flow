package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Steps such as Sort and Remove Duplicates take the names of fields as one text
// with commas between them. People's columns are called "Place, date of birth",
// "Start: time" or "name " with a space at its end, so the names are read with the
// items at hand: what is a column of theirs is one name.

// fieldNames is the names in a list of fields.
func fieldNames(value string, streams ...[]workflow.Item) []string {
	names := splitFieldList(value)
	columns := oddColumns(names, streams)
	if len(columns) == 0 {
		return names
	}
	return joinNames(value, func(entry string) (string, bool) {
		column, found := columns[entry]
		return column, found
	}, func(entry string) string { return entry })
}

// fieldName is the one field a parameter names.
func fieldName(value string, streams ...[]workflow.Item) string {
	name := strings.TrimSpace(value)
	if column, found := oddColumns([]string{name}, streams)[name]; found {
		return column
	}
	return name
}

// sortKey is a field to sort by.
type sortKey struct {
	field      string
	descending bool
}

// sortKeys is the fields in a list to sort by, each with ":desc" after it for the
// other direction.
func sortKeys(value string, items []workflow.Item) []sortKey {
	entries := splitFieldList(value)
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = readSortKey(entry).field
	}
	columns := oddColumns(names, [][]workflow.Item{items})
	return joinNames(value, func(entry string) (sortKey, bool) {
		if column, found := columns[entry]; found {
			return sortKey{field: column}, true
		}
		at := strings.LastIndex(entry, ":")
		if at < 0 {
			return sortKey{}, false
		}
		direction := strings.TrimSpace(entry[at+1:])
		column, found := columns[strings.TrimSpace(entry[:at])]
		return sortKey{column, strings.EqualFold(direction, "desc")},
			found && (strings.EqualFold(direction, "desc") || strings.EqualFold(direction, "asc"))
	}, readSortKey)
}

func readSortKey(entry string) sortKey {
	name, direction, _ := strings.Cut(entry, ":")
	return sortKey{strings.TrimSpace(name), strings.EqualFold(strings.TrimSpace(direction), "desc")}
}

// joinNames reads a list, taking for each entry the longest piece of the text that
// is a column, and else what is up to the next comma.
func joinNames[T any](value string, column func(entry string) (T, bool), plain func(entry string) T) []T {
	parts := strings.Split(value, ",")
	names := make([]T, 0, len(parts))
	for start := 0; start < len(parts); {
		next := start + 1
		name, found := column(strings.TrimSpace(parts[start]))
		for end := len(parts); end > next; end-- {
			if longer, whole := column(strings.TrimSpace(strings.Join(parts[start:end], ","))); whole {
				name, found, next = longer, true, end
				break
			}
		}
		if entry := strings.TrimSpace(parts[start]); found {
			names = append(names, name)
		} else if entry != "" {
			names = append(names, plain(entry))
		}
		start = next
	}
	return names
}

// oddColumns is the columns whose name a list cannot be split into, by their name
// without the spaces around it. There are none to look for when the first item of
// every stream has all of the names as they stand, which is nearly always.
func oddColumns(names []string, streams [][]workflow.Item) map[string]string {
	missing := false
	for _, items := range streams {
		for _, name := range names {
			if len(items) > 0 && !missing {
				_, found := lookupPath(items[0].JSON, name)
				missing = !found
			}
		}
	}
	if !missing {
		return nil
	}
	var columns map[string]string
	for _, items := range streams {
		for _, item := range items {
			for key := range item.JSON {
				name := strings.TrimSpace(key)
				if name == key && !strings.ContainsAny(key, ",:") {
					continue
				}
				if _, taken := item.JSON[name]; taken && name != key {
					continue
				}
				if columns == nil {
					columns = map[string]string{}
				}
				if other, taken := columns[name]; !taken || key < other {
					columns[name] = key
				}
			}
		}
	}
	return columns
}
