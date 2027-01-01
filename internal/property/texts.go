package property

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ExpressionAs is the key of an expression marker that says what its result is for:
// the kind of a boolean or a number property. ReadTexts writes it, in the copy that
// a run reads, and the evaluator reads a text that the expression gives by it.
const ExpressionAs = "as"

// plainNumber is a text that is a number and nothing else. A currency, a unit or
// 1,000 is the author's to sort out: nobody can say which number was meant.
var plainNumber = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)

// mostExact is the largest whole number that every number below it is exact to.
const mostExact = 1 << 53

// ReadText reads a text that a boolean or a number property holds: "true" and
// "false" in the one, a plain number in the other. An agent, a form or the API can
// write a setting so. ok is false for any other text and any other kind.
func ReadText(kind Kind, text string) (value any, ok bool) {
	text = strings.TrimSpace(text)
	switch kind {
	case KindBoolean:
		if strings.EqualFold(text, "true") {
			return true, true
		}
		return false, strings.EqualFold(text, "false")
	case KindNumber:
		if !plainNumber.MatchString(text) {
			return nil, false
		}
		number, err := strconv.ParseFloat(text, 64)
		// An ID longer than a number is exact to stays the text it is.
		if err != nil || number > mostExact || number < -mostExact {
			return nil, false
		}
		return number, true
	}
	return nil, false
}

// ReadTexts reads the texts in the boolean and number properties of a node's
// parameters as the values they say, at any depth of its collections, and marks the
// expressions there with what their result is for. It reports whether there were any:
// parameters without come back as they are. The caller's are never written to.
func ReadTexts(properties []PropertyDefinition, parameters map[string]any, typeVersion string) (map[string]any, bool) {
	read := func(kind Kind, _ []any, value any) any {
		switch typed := value.(type) {
		case string:
			if settled, ok := ReadText(kind, typed); ok {
				return settled
			}
		case map[string]any:
			if ExpressionMarker(typed) {
				return map[string]any{"mode": typed["mode"], "value": typed["value"], ExpressionAs: string(kind)}
			}
		}
		return nil
	}
	return walkTexts(properties, parameters, nil, typeVersion, nil, read)
}

// UnreadText is a text in a boolean or number property that says neither.
type UnreadText struct {
	Path []any
	Kind Kind
}

// UnreadTexts finds the texts in boolean and number properties that count as
// nothing set. One left empty says nothing, and one with {{ }} in it is another
// mistake, so neither is among them.
func UnreadTexts(properties []PropertyDefinition, parameters map[string]any, typeVersion string) []UnreadText {
	var unread []UnreadText
	walkTexts(properties, parameters, nil, typeVersion, nil, func(kind Kind, path []any, value any) any {
		text, isText := value.(string)
		if _, ok := ReadText(kind, text); isText && !ok && strings.TrimSpace(text) != "" && !strings.Contains(text, "{{") {
			unread = append(unread, UnreadText{Path: slices.Clone(path), Kind: kind})
		}
		return nil
	})
	slices.SortFunc(unread, func(one, other UnreadText) int { return slices.Compare(pathTexts(one.Path), pathTexts(other.Path)) })
	return unread
}

// pathTexts is a path to sort by.
func pathTexts(path []any) []string {
	texts := make([]string, len(path))
	for index, step := range path {
		texts[index] = text(step)
		if position, isPosition := step.(int); isPosition {
			texts[index] = fmt.Sprintf("%06d", position)
		}
	}
	return texts
}

// readText answers what to put in the place of a value, or nil to leave it.
type readText func(kind Kind, path []any, value any) any

// walkTexts calls read for every text and expression in a boolean or number
// property. outer is what the fields around a nested group hold, which a rule of a
// nested field may ask for. A map that changes is copied first.
func walkTexts(properties []PropertyDefinition, parameters, outer map[string]any, typeVersion string, path []any, read readText) (map[string]any, bool) {
	changed := false
	set := func(key string, value any) {
		if !changed {
			copied := make(map[string]any, len(parameters))
			for name, stored := range parameters {
				copied[name] = stored
			}
			parameters, changed = copied, true
		}
		parameters[key] = value
	}
	var unsure []string
	for index := range properties {
		declared := &properties[index]
		value, stored := parameters[declared.Key]
		if !stored || !mayHoldText(declared.Kind, value) {
			continue
		}
		if sharesKey(properties, index) {
			// Two properties with one key, each for a setting of its own. Which of
			// them counts is asked once the other switches are read.
			if !slices.Contains(unsure, declared.Key) {
				unsure = append(unsure, declared.Key)
			}
			continue
		}
		if settled, differs := walkValue(declared, value, parameters, outer, typeVersion, append(path, declared.Key), read); differs {
			set(declared.Key, settled)
		}
	}
	for _, key := range unsure {
		around := WithDefaults(properties, beside(outer, parameters))
		shown, found := shownProperty(properties, around, typeVersion, key)
		if !found || !VisibleProperty(shown, around, typeVersion) {
			continue
		}
		if settled, differs := walkValue(&shown, parameters[key], parameters, outer, typeVersion, append(path, key), read); differs {
			set(key, settled)
		}
	}
	return parameters, changed
}

func beside(outer, parameters map[string]any) map[string]any {
	if len(outer) == 0 {
		return parameters
	}
	both := make(map[string]any, len(outer)+len(parameters))
	for key, value := range outer {
		both[key] = value
	}
	for key, value := range parameters {
		both[key] = value
	}
	return both
}

// mayHoldText leaves out at once what most settings are.
func mayHoldText(kind Kind, value any) bool {
	switch kind {
	case KindBoolean, KindNumber, KindCollection, KindFixedCollection:
	default:
		return false
	}
	switch value.(type) {
	case string, map[string]any, []any:
		return true
	}
	return false
}

// sharesKey is whether another property with the same key has another kind, or
// fields of its own.
func sharesKey(properties []PropertyDefinition, index int) bool {
	declared := &properties[index]
	for other := range properties {
		if other == index || properties[other].Key != declared.Key {
			continue
		}
		if properties[other].Kind != declared.Kind || declared.Kind == KindCollection || declared.Kind == KindFixedCollection {
			return true
		}
	}
	return false
}

func walkValue(declared *PropertyDefinition, value any, parameters, outer map[string]any, typeVersion string, path []any, read readText) (any, bool) {
	// One entry of a list, or the value itself where it is not one.
	each := func(one func(value any, path []any) (any, bool)) (any, bool) {
		list, isList := value.([]any)
		if !isList {
			return one(value, path)
		}
		changed := false
		for position, entry := range list {
			if settled, differs := one(entry, append(path, position)); differs {
				if !changed {
					list, changed = slices.Clone(list), true
				}
				list[position] = settled
			}
		}
		return list, changed
	}
	switch declared.Kind {
	case KindBoolean, KindNumber:
		return each(func(value any, path []any) (any, bool) {
			settled := read(declared.Kind, path, value)
			return settled, settled != nil
		})
	case KindCollection:
		around := beside(outer, parameters)
		return each(func(value any, path []any) (any, bool) {
			fields, isGroup := value.(map[string]any)
			if !isGroup || ExpressionMarker(fields) {
				return nil, false
			}
			settled, differs := walkTexts(declared.Fields, fields, around, typeVersion, path, read)
			return settled, differs
		})
	case KindFixedCollection:
		groups, isObject := value.(map[string]any)
		if !isObject || ExpressionMarker(groups) {
			return nil, false
		}
		around, changed := beside(outer, parameters), false
		for _, group := range declared.Groups {
			held, stored := groups[group.Key]
			if !stored {
				continue
			}
			rows := PropertyDefinition{Key: group.Key, Kind: KindCollection, Fields: group.Fields}
			if settled, differs := walkValue(&rows, held, nil, around, typeVersion, append(path, group.Key), read); differs {
				if !changed {
					copied := make(map[string]any, len(groups))
					for key, stored := range groups {
						copied[key] = stored
					}
					groups, changed = copied, true
				}
				groups[group.Key] = settled
			}
		}
		return groups, changed
	}
	return nil, false
}
