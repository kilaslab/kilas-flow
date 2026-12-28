package expression

import "strings"

// A `/` is a division, the start of a regular expression or that of a comment,
// and what stands before it says which. Three places have to agree on it: the
// search for the `}}` that ends an expression, the search for the `}` that ends
// a `${ … }`, and the parser. Quotes and braces inside a regular expression or a
// comment close nothing.

// slashes tells the slashes of one text apart, from its start on.
type slashes struct {
	// commentEnd is where the last comment ended, and beforeComment the last
	// character that counts before it, or -1.
	commentEnd, beforeComment int
	// open is whether one was found that never ends. The text is no expression
	// then, and looking for the end of every later one would take the square of
	// its length.
	open bool
}

// skip is the index of the last byte of the comment or the regular expression
// that begins with the `/` at index, or false for a division. from is where the
// expression begins.
func (seen *slashes) skip(text string, from, index int) (last int, skipped bool) {
	if seen.open {
		return 0, false
	}
	if index+1 < len(text) && (text[index+1] == '/' || text[index+1] == '*') {
		end := commentEnd(text, index)
		if end < 0 {
			seen.open = true
			return 0, false
		}
		seen.beforeComment = seen.before(text, from, index)
		seen.commentEnd = end
		return end - 1, true
	}
	if !beginsValue(text, from, seen.before(text, from, index)) {
		return 0, false
	}
	end := patternEnd(text, index)
	if end < 0 {
		seen.open = true
		return 0, false
	}
	return end - 1, true
}

// before is the last character before index that is not white space or a
// comment, or -1.
func (seen *slashes) before(text string, from, index int) int {
	for index--; index >= from; index-- {
		if seen.commentEnd > from && index == seen.commentEnd-1 {
			if seen.beforeComment < from {
				return -1
			}
			return seen.beforeComment
		}
		switch text[index] {
		case ' ', '\t', '\n', '\r':
		default:
			return index
		}
	}
	return -1
}

// beginsValue reports whether a value begins after the character at that index,
// so that a `/` there is no division.
func beginsValue(text string, from, last int) bool {
	if last < from {
		return true
	}
	switch char := text[last]; {
	case char == ')', char == ']', char == '}', char == '\'', char == '"', char == '`', char == '.':
		return false
	case isWordByte(char):
		// `return /a/.test(b)`: a statement begins with that word, and a name
		// never stands there.
		if char != 'n' {
			return false
		}
		start := last
		for start > from && isWordByte(text[start-1]) {
			start--
		}
		if text[start:last+1] != "return" {
			return false
		}
		for start--; start >= from; start-- {
			if strings.IndexByte(" \t\n\r", text[start]) < 0 {
				return strings.IndexByte(";{})", text[start]) >= 0
			}
		}
		return false
	}
	return true
}

func isWordByte(char byte) bool {
	return char == '$' || char == '_' || char >= 0x80 || char >= '0' && char <= '9' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

// commentEnd is where the comment that begins at index ends, or -1. One that
// runs to the end of its line ends before a `}}` too, which ends the expression.
func commentEnd(text string, index int) int {
	rest := text[index+2:]
	if text[index+1] == '*' {
		end := strings.Index(rest, "*/")
		if end < 0 {
			return -1
		}
		return index + 2 + end + 2
	}
	if line := strings.IndexAny(rest, "\n\r"); line >= 0 {
		rest = rest[:line]
	}
	if close := strings.Index(rest, "}}"); close >= 0 {
		rest = rest[:close]
	}
	return index + 2 + len(rest)
}

// patternEnd is where the regular expression that begins at index ends, with its
// flags, or -1 when it does not end on its line.
func patternEnd(text string, index int) int {
	class := false
	for index++; index < len(text); index++ {
		switch text[index] {
		case '\\':
			if index++; index < len(text) && (text[index] == '\n' || text[index] == '\r') {
				return -1
			}
		case '\n', '\r':
			return -1
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if class {
				continue
			}
			for index++; index < len(text) && isWordByte(text[index]); index++ {
			}
			return index
		}
	}
	return -1
}
