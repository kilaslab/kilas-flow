package consumer

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const (
	// storingBudget is what all messages may take that are being written as
	// JSON and stored at this moment. It is a budget of its own: whoever has a
	// part of it needs nothing more to finish, so nobody waits for ever, while
	// messages that wait for the workspace's queue are not encoded yet.
	storingBudget = 128 << 20
	// storingCopies is how many times its encoded size a message takes while it
	// is stored: the encoder's buffer, its result and the database driver's.
	storingCopies = 4
	// valueBytes stands for a number, a time or whatever else is short.
	valueBytes = 32
)

// encodedSize is about how many bytes a message takes as JSON, and rather too
// many than too few. A control character, or a < in a text, is written as six
// bytes, so a message can be six times as large there as it was at the broker.
func encodedSize(value any) int64 {
	switch typed := value.(type) {
	case string:
		return textSize(typed)
	case json.RawMessage:
		return int64(len(typed)) + 5*int64(marks(string(typed)))
	case []byte:
		return int64(len(typed))/3*4 + valueBytes
	case map[string]any:
		size := int64(2)
		for key, entry := range typed {
			size += textSize(key) + encodedSize(entry) + 2
		}
		return size
	case []any:
		size := int64(2)
		for _, entry := range typed {
			size += encodedSize(entry) + 1
		}
		return size
	default:
		return valueBytes
	}
}

func textSize(text string) int64 {
	const quotes = 2
	wide := 0
	if utf8.ValidString(text) {
		for index := range len(text) {
			if text[index] < 0x20 {
				wide++
			}
		}
	} else {
		for index := range len(text) {
			if text[index] < 0x20 || text[index] >= utf8.RuneSelf {
				wide++
			}
		}
	}
	escaped := strings.Count(text, `"`) + strings.Count(text, `\`)
	return int64(len(text)) + 5*int64(wide+marks(text)) + int64(escaped) + quotes
}

// marks counts the characters that JSON for a web page may not have as they are.
func marks(text string) int {
	return strings.Count(text, "<") + strings.Count(text, ">") + strings.Count(text, "&")
}
