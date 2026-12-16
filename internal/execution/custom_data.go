package execution

import (
	"errors"
	"fmt"
	"sort"
	"unicode/utf8"
)

// Custom execution data is what a workflow says about its own run: up to ten
// key/value pairs an Execution Data node saves on the execution, so a host can
// find "the run for order 1234" in history. The limits are n8n's, so a
// workflow imported from n8n tags its runs exactly as it did there.
const (
	// MaxCustomDataEntries is how many keys one execution may carry.
	MaxCustomDataEntries = 10
	// MaxCustomDataKeyLength bounds a key, in characters.
	MaxCustomDataKeyLength = 50
	// MaxCustomDataValueLength bounds a value, in characters. A longer value
	// is cut to this length, as n8n cuts it.
	MaxCustomDataValueLength = 255
)

// ErrCustomDataLimit reports a write that would leave an execution with more
// than MaxCustomDataEntries keys.
var ErrCustomDataLimit = errors.New("execution custom data limit reached")

// ValidCustomDataKey reports whether key may name a custom data entry: 1 to
// MaxCustomDataKeyLength characters from A-Z, a-z, 0-9 and _, which is the set
// n8n accepts. A key that could hold anything else would need escaping in
// every place a host writes one back, a query string first among them.
func ValidCustomDataKey(key string) bool {
	if key == "" || len(key) > MaxCustomDataKeyLength {
		return false
	}
	for index := 0; index < len(key); index++ {
		switch character := key[index]; {
		case character >= 'a' && character <= 'z',
			character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9',
			character == '_':
		default:
			return false
		}
	}
	return true
}

// CustomDataKeyProblem says what is wrong with a key, or nothing when it is
// valid, worded for the author who typed it.
func CustomDataKeyProblem(key string) string {
	switch {
	case key == "":
		return "the key is empty"
	case utf8.RuneCountInString(key) > MaxCustomDataKeyLength:
		return fmt.Sprintf("the key %q is longer than %d characters", key, MaxCustomDataKeyLength)
	case !ValidCustomDataKey(key):
		return fmt.Sprintf("the key %q may only use the characters A-Z, a-z, 0-9 and _", key)
	}
	return ""
}

// TruncateCustomDataValue cuts a value to MaxCustomDataValueLength characters,
// never inside a character.
func TruncateCustomDataValue(value string) string {
	if utf8.RuneCountInString(value) <= MaxCustomDataValueLength {
		return value
	}
	count := 0
	for index := range value {
		if count == MaxCustomDataValueLength {
			return value[:index]
		}
		count++
	}
	return value
}

// ValidateCustomData checks a whole map against the limits, as a store checks
// what it is about to hold.
func ValidateCustomData(data map[string]string) error {
	if len(data) > MaxCustomDataEntries {
		return fmt.Errorf("%w: %d keys, at most %d", ErrCustomDataLimit, len(data), MaxCustomDataEntries)
	}
	for _, key := range SortedCustomDataKeys(data) {
		if problem := CustomDataKeyProblem(key); problem != "" {
			return errors.New(problem)
		}
		if utf8.RuneCountInString(data[key]) > MaxCustomDataValueLength {
			return fmt.Errorf("the value of %q is longer than %d characters", key, MaxCustomDataValueLength)
		}
	}
	return nil
}

// SortedCustomDataKeys returns a map's keys in order, so everything built from
// one reads the same way every time.
func SortedCustomDataKeys(data map[string]string) []string {
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
