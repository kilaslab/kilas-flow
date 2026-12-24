package expression

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf8"
)

// Characters of a text by their position. A position is a number of characters
// and a text is bytes, so finding one means walking there. That is done in
// place: a copy of the text as a list of characters takes four times its memory,
// to answer with one of them.

// walkRunes goes count characters into a text and answers where that is, how
// many there were, and how many of those had to be read one at a time. A byte
// that is no character counts as one, as in a Go string's own conversion.
func walkRunes(text string, count int) (offset, walked, slow int) {
	for walked < count && offset < len(text) {
		if count-walked >= 8 && len(text)-offset >= 8 {
			// Eight characters of plain ASCII at a time.
			word := []byte(text[offset : offset+8])
			if binary.LittleEndian.Uint64(word)&0x8080808080808080 == 0 {
				offset += 8
				walked += 8
				continue
			}
		}
		size := 1
		if text[offset] >= utf8.RuneSelf {
			_, size = utf8.DecodeRuneInString(text[offset:])
		}
		offset += size
		walked++
		slow++
	}
	return offset, walked, slow
}

// walk is walkRunes with its steps counted.
func (e *evaluator) walk(text string, count int) (offset, walked int, err error) {
	offset, walked, slow := walkRunes(text, count)
	return offset, walked, e.charge(offset/(copyRate/2) + slow/(convertRate/2))
}

// length is a text's `length`.
func (e *evaluator) length(text string) (any, error) {
	_, length, err := e.walk(text, math.MaxInt)
	return float64(length), err
}

// charAt is the character at a position, and false when the text ends before it.
func (e *evaluator) charAt(text string, position int) (string, bool, error) {
	offset, _, err := e.walk(text, position)
	if err != nil || offset >= len(text) {
		return "", false, err
	}
	char, _ := utf8.DecodeRuneInString(text[offset:])
	return string(char), true, e.hold(textHeader)
}

// between is the characters of a text from start up to end, which are positions
// in it.
func (e *evaluator) between(text string, start, end int) (string, error) {
	first, _, err := e.walk(text, start)
	if err != nil {
		return "", err
	}
	length, _, err := e.walk(text[first:], end-start)
	if err != nil {
		return "", err
	}
	piece := text[first : first+length]
	if utf8.ValidString(piece) {
		return e.part(piece, text)
	}
	return e.valid(piece)
}

// valid is a text in which every byte that is no character became the one that
// says so.
func (e *evaluator) valid(text string) (string, error) {
	if utf8.ValidString(text) {
		return text, nil
	}
	if err := e.holdText(3 * len(text)); err != nil {
		return "", err
	}
	return strings.Map(func(char rune) rune { return char }, text), nil
}
