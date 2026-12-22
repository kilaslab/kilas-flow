package execution

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// redactScan redacts a valid JSON text in one pass over its bytes, without
// decoding it. ok is false when the text needs the decoding path instead; the
// caller must then ignore the first result.
//
// Every node's input and output crosses Redact on its way to storage and to
// the live feed, and almost none of them hold a credential. Decoding and
// encoding each one to find that out was more than half of the processor time
// of a run over a thousand items.
//
// What it returns decodes to exactly what redactValue makes of the same text
// (FuzzRedactScanMatchesDecoding holds the two together), and a text with
// nothing to withhold comes back as the slice that went in. It hands over
// rather than guess in three cases:
//
//   - text the decoder would repair (invalid UTF-8, a surrogate escape), which
//     must reach storage repaired;
//   - a `{"name": …, "value": …}` pair naming a sensitive header, where the
//     value may stand before the name that condemns it;
//   - text that is not laid out as the scan expects, which a valid text always
//     is.
func redactScan(payload []byte) (redacted []byte, ok bool) {
	if !utf8.Valid(payload) {
		return nil, false
	}
	kept := 0 // everything before this offset is already in redacted
	for index := 0; index < len(payload); {
		if payload[index] != '"' {
			index++
			continue
		}
		end, plain := stringEnd(payload, index)
		if end < 0 {
			return nil, false
		}
		value := skipSpace(payload, end)
		if value >= len(payload) || payload[value] != ':' {
			// A string that no colon follows is a value, not a key.
			index = end
			continue
		}
		value = skipSpace(payload, value+1)
		if value >= len(payload) {
			return nil, false
		}
		key, decoded := stringText(payload[index:end], plain)
		if !decoded {
			return nil, false
		}
		if sensitiveKeyText(key) {
			after := valueEnd(payload, value)
			if after < 0 {
				return nil, false
			}
			redacted = append(redacted, payload[kept:value]...)
			redacted = append(redacted, `"`+RedactedValue+`"`...)
			kept, index = after, after
			continue
		}
		if payload[value] == '"' && normalizedKeyIs(key, headerPairKeys.name) {
			nameEnd, namePlain := stringEnd(payload, value)
			if nameEnd < 0 {
				return nil, false
			}
			name, decoded := stringText(payload[value:nameEnd], namePlain)
			if !decoded || sensitiveKeyText(name) {
				return nil, false
			}
			index = nameEnd
			continue
		}
		index = value
	}
	if kept == 0 {
		return payload, true
	}
	return append(redacted, payload[kept:]...), true
}

// stringEnd returns the offset after the closing quote of the string that
// opens at start, and whether the string holds no escape. It returns -1 for a
// string that never closes or that carries a surrogate escape, whose pairing
// is the decoder's to judge.
func stringEnd(payload []byte, start int) (end int, plain bool) {
	index := start + 1
	next := bytes.IndexByte(payload[index:], '"')
	if next < 0 {
		return -1, false
	}
	if bytes.IndexByte(payload[index:index+next], '\\') < 0 {
		return index + next + 1, true
	}
	for index < len(payload) {
		switch payload[index] {
		case '"':
			return index + 1, false
		case '\\':
			if index+2 < len(payload) && payload[index+1] == 'u' && (payload[index+2] == 'd' || payload[index+2] == 'D') {
				return -1, false
			}
			index += 2
		default:
			index++
		}
	}
	return -1, false
}

// stringText is what a quoted JSON string says.
func stringText(quoted []byte, plain bool) ([]byte, bool) {
	if plain {
		return quoted[1 : len(quoted)-1], true
	}
	var text string
	if err := json.Unmarshal(quoted, &text); err != nil {
		return nil, false
	}
	return []byte(text), true
}

// valueEnd returns the offset after the value that starts at start, or -1.
func valueEnd(payload []byte, start int) int {
	depth := 0
	for index := start; index < len(payload); {
		switch payload[index] {
		case '"':
			end, _ := stringEnd(payload, index)
			if end < 0 {
				return -1
			}
			index = end
		case '{', '[':
			depth++
			index++
			continue
		case '}', ']':
			depth--
			index++
		case ',', ':', ' ', '\t', '\r', '\n':
			index++
			continue
		default:
			// A number, true, false or null runs to the next delimiter.
			for index < len(payload) && bytes.IndexByte([]byte(",:]} \t\r\n"), payload[index]) < 0 {
				index++
			}
		}
		if depth == 0 {
			return index
		}
	}
	return -1
}

func skipSpace(payload []byte, index int) int {
	for index < len(payload) {
		switch payload[index] {
		case ' ', '\t', '\r', '\n':
			index++
		default:
			return index
		}
	}
	return index
}

// normalizedKeyRoom holds any normalized key worth looking up: the longest
// name in sensitiveKeys, its optional x prefix, and one byte more.
const normalizedKeyRoom = 24

// normalizeKeyInto is normalizeKey for an ASCII key, into the caller's buffer.
// It answers fits false for a key longer than anything it could match, and
// ascii false for one normalizeKey has to handle.
func normalizeKeyInto(buffer *[normalizedKeyRoom]byte, key []byte) (length int, fits, ascii bool) {
	fits = true
	for _, letter := range key {
		switch {
		case letter >= utf8.RuneSelf:
			return 0, false, false
		case letter == '-' || letter == '_' || letter == ' ' || letter == '.':
			continue
		case letter >= 'A' && letter <= 'Z':
			letter += 'a' - 'A'
		}
		if length == len(buffer) {
			// Keep reading: a later letter may still not be ASCII.
			fits = false
			continue
		}
		buffer[length] = letter
		length++
	}
	return length, fits, true
}

// sensitiveKeyText is isSensitiveKey without an allocation for ASCII keys.
func sensitiveKeyText(key []byte) bool {
	var buffer [normalizedKeyRoom]byte
	length, fits, ascii := normalizeKeyInto(&buffer, key)
	if !ascii {
		return isSensitiveKey(string(key))
	}
	if !fits {
		return false
	}
	if _, found := sensitiveKeys[string(buffer[:length])]; found {
		return true
	}
	if length > 0 && buffer[0] == 'x' {
		_, found := sensitiveKeys[string(buffer[1:length])]
		return found
	}
	return false
}

func normalizedKeyIs(key []byte, want string) bool {
	var buffer [normalizedKeyRoom]byte
	length, fits, ascii := normalizeKeyInto(&buffer, key)
	if !ascii {
		return normalizeKey(string(key)) == want
	}
	return fits && string(buffer[:length]) == want
}
