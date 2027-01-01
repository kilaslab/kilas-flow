package nodes

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A field inside another one is written as an expression writes it: customer.name,
// items[0].price, or ["No. HP"] for a name that holds a dot itself.

// maxListGrowth bounds by how many places one name can make lists longer: the name may
// come from data.
const maxListGrowth = 1000

// splitPath is the names a path goes through, a place in a list being its number. A
// name whose brackets mean nothing, such as "Price [USD]", is split at its dots.
func splitPath(path string) []string {
	if !strings.Contains(path, "[") {
		return strings.Split(path, ".")
	}
	names := make([]string, 0, 4)
	for rest := path; rest != ""; {
		if rest[0] != '[' {
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				return append(names, rest)
			}
			name := rest[:end]
			if name == "" || rest[end] == '[' && strings.HasSuffix(name, " ") {
				return strings.Split(path, ".")
			}
			names, rest = append(names, name), rest[end:]
		} else {
			name, after, bracketed := readBracket(rest)
			if !bracketed {
				return strings.Split(path, ".")
			}
			names, rest = append(names, name), after
		}
		if rest != "" && rest[0] == '.' {
			if rest = rest[1:]; rest == "" || rest[0] == '[' {
				return strings.Split(path, ".")
			}
		} else if rest != "" && rest[0] != '[' {
			return strings.Split(path, ".")
		}
	}
	return names
}

// readBracket reads [0], ['name'] or ["name"] at the start of text.
func readBracket(text string) (name, after string, found bool) {
	inside := text[1:]
	if inside != "" && (inside[0] == '"' || inside[0] == '\'') {
		name, after, found = strings.Cut(inside[1:], inside[:1]+"]")
		return name, after, found && name != ""
	}
	name, after, found = strings.Cut(inside, "]")
	_, isPlace := placeOf(name)
	return name, after, found && isPlace
}

func placeOf(name string) (int, bool) {
	if name == "" || len(name) > 9 || name[0] == '0' && len(name) > 1 {
		return 0, false
	}
	for _, digit := range name {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	place, err := strconv.Atoi(name)
	return place, err == nil
}

// stepInto is what a value holds under a name, or at a place where it is a list.
func stepInto(value any, name string) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		next, found := typed[name]
		return next, found
	case []any:
		if place, isPlace := placeOf(name); isPlace && place < len(typed) {
			return typed[place], true
		}
	}
	return nil, false
}

// writePath is setPath for a path that goes through lists: items[0].price makes a
// list with one object where there is none, and else writes into the one there.
func writePath(ctx context.Context, object map[string]any, path string, value any) error {
	if _, found := object[path]; found {
		object[path] = value
		return nil
	}
	names := splitPath(path)
	if len(names) > maxPathDepth {
		return tooDeep(path)
	}
	// What is at each name on the way, from the outside in, and then put back from
	// the inside out: a list that gets longer is another one.
	held := make([]any, len(names))
	held[0] = object
	for at, name := range names[:len(names)-1] {
		next, _ := stepInto(held[at], name)
		switch next.(type) {
		case map[string]any, []any:
		default:
			if _, isPlace := placeOf(names[at+1]); isPlace {
				next = []any{}
			} else {
				next = map[string]any{}
			}
		}
		if _, isPlace := placeOf(names[at+1]); !isPlace {
			if _, isList := next.([]any); isList {
				next = map[string]any{}
			}
		}
		held[at+1] = next
	}
	grows := 0
	for at, name := range names {
		if list, isList := held[at].([]any); isList {
			place, _ := placeOf(name)
			grows += max(place+1-len(list), 0)
		}
	}
	if grows > maxListGrowth {
		return fmt.Errorf("the field name %q makes lists %d places longer; a name can do so by up to %d", truncateUTF8(path, 40), grows, maxListGrowth)
	}
	if err := runmemory.Gather(ctx, int64(grows)*anyBytes); grows > 0 && err != nil {
		return err
	}
	for at := len(names) - 1; at >= 0; at-- {
		switch typed := held[at].(type) {
		case map[string]any:
			typed[names[at]] = value
			value = typed
		case []any:
			place, _ := placeOf(names[at])
			for len(typed) <= place {
				typed = append(typed, nil)
			}
			typed[place] = value
			value = typed
		}
	}
	return nil
}
