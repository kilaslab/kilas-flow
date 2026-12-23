package signin

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"strings"
)

// codeAlphabet has no 0, 1, I or O, which a person copying a code by hand
// takes for each other. Its 32 letters make one byte in eight whole.
const codeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// codeLetters letters of 5 bits each are 80 bits: more than anybody guesses
// over a network before the owner has finished typing.
const codeLetters = 16

// NewCode makes a setup code, in groups of four.
func NewCode() (string, error) {
	random := make([]byte, codeLetters)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("make a setup code: %w", err)
	}
	var code strings.Builder
	for index, value := range random {
		if index > 0 && index%4 == 0 {
			code.WriteByte('-')
		}
		code.WriteByte(codeAlphabet[int(value)%len(codeAlphabet)])
	}
	return code.String(), nil
}

// MatchCode compares a code somebody typed with the stored one, in constant
// time and without minding case, spaces or dashes. An empty stored code matches
// nothing.
func MatchCode(presented, stored string) bool {
	want := plainCode(stored)
	return want != "" && subtle.ConstantTimeCompare([]byte(plainCode(presented)), []byte(want)) == 1
}

func plainCode(code string) string {
	return strings.Map(func(letter rune) rune {
		if letter == '-' || letter == ' ' {
			return -1
		}
		return letter
	}, strings.ToUpper(strings.TrimSpace(code)))
}
