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
	odd := oddColumns(names, streams)
	if len(odd.columns) == 0 {
		return names
	}
	return joinNames(value, odd, func(entry string) (string, bool) {
		column, found := odd.columns[entry]
		return column, found
	}, func(entry string) string { return entry }, func(name string) string { return name })
}

// fieldName is the one field a parameter names.
func fieldName(value string, streams ...[]workflow.Item) string {
	name := strings.TrimSpace(value)
	if column, found := oddColumns([]string{name}, streams).columns[name]; found {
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
	odd := oddColumns(names, [][]workflow.Item{items})
	return joinNames(value, odd, func(entry string) (sortKey, bool) {
		if column, found := odd.columns[entry]; found {
			return sortKey{field: column}, true
		}
		at := strings.LastIndex(entry, ":")
		if at < 0 {
			return sortKey{}, false
		}
		direction := strings.TrimSpace(entry[at+1:])
		column, found := odd.columns[strings.TrimSpace(entry[:at])]
		return sortKey{column, strings.EqualFold(direction, "desc")},
			found && (strings.EqualFold(direction, "desc") || strings.EqualFold(direction, "asc"))
	}, readSortKey, func(key sortKey) string { return key.field })
}

func readSortKey(entry string) sortKey {
	name, direction, _ := strings.Cut(entry, ":")
	return sortKey{strings.TrimSpace(name), strings.EqualFold(strings.TrimSpace(direction), "desc")}
}

// joinNames reads a list, taking for each entry the longest piece of the text that
// is a column, and else what is up to the next comma. A piece whose names are all
// there by themselves is those names.
func joinNames[T any](value string, odd oddNames, column func(entry string) (T, bool), plain func(entry string) T, field func(T) string) []T {
	parts := strings.Split(value, ",")
	names := make([]T, 0, len(parts))
	for start := 0; start < len(parts); {
		entry := strings.TrimSpace(parts[start])
		// The first part from here on that is no field by itself. A longer name has it.
		lacking := -1
		for index := start; index < min(len(parts), start+odd.parts); index++ {
			if odd.missing[field(plain(strings.TrimSpace(parts[index])))] {
				lacking = index
				break
			}
		}
		next, found := start+1, false
		if lacking >= 0 {
			for end := min(len(parts), start+odd.parts); end > lacking && !found; end-- {
				if name, whole := column(strings.TrimSpace(strings.Join(parts[start:end], ","))); whole {
					names, found, next = append(names, name), true, end
				}
			}
		}
		if !found && entry != "" {
			names = append(names, plain(entry))
		}
		start = next
	}
	return names
}

// oddNames is what a list of names needs to know of the items to be read.
type oddNames struct {
	// missing is the names that no item has.
	missing map[string]bool
	// columns is the columns whose name a list cannot be split into, by their name
	// without the spaces around it.
	columns map[string]string
	// parts is into how many the commas split the longest of them.
	parts int
}

// oddColumns looks for such columns only when a name is in none of the items, so
// that a list means the same whatever order the items come in.
func oddColumns(names []string, streams [][]workflow.Item) oddNames {
	odd := oddNames{missing: map[string]bool{}}
	items := 0
	for _, stream := range streams {
		items += len(stream)
	}
	if items == 0 {
		return odd
	}
	for _, name := range names {
		if !anyHas(name, streams) {
			odd.missing[name] = true
		}
	}
	if len(odd.missing) == 0 {
		return odd
	}
	for _, stream := range streams {
		for _, item := range stream {
			for key := range item.JSON {
				name := strings.TrimSpace(key)
				if name == key && !strings.ContainsAny(key, ",:") {
					continue
				}
				if odd.columns == nil {
					odd.columns = map[string]string{}
				}
				if other, taken := odd.columns[name]; !taken || key < other {
					odd.columns[name] = key
					odd.parts = max(odd.parts, strings.Count(name, ",")+1)
				}
			}
		}
	}
	return odd
}

func anyHas(name string, streams [][]workflow.Item) bool {
	for _, stream := range streams {
		for _, item := range stream {
			if _, found := lookupPath(item.JSON, name); found {
				return true
			}
		}
	}
	return false
}
