package expression

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Text as a number, by JavaScript's rules. Go's own parsers read another
// language: they take "inf", "nan", "1_000" and hexadecimal fractions, refuse
// "0x10", and call "1e400" an error where JavaScript has Infinity.

// jsSpace is the white space JavaScript skips around a number: Unicode's, with
// the byte order mark a CSV file can begin with, and without the C1 control
// Go counts as a space.
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

func isJSSpace(char rune) bool {
	if char < utf8.RuneSelf {
		return char == ' ' || char >= '\t' && char <= '\r'
	}
	return strings.ContainsRune(jsSpace, char)
}

// decimalLength is how much of a text, from its start, is a decimal number:
// '5.', '.5', '1e3' and '-Infinity' whole, one byte of '1e' and '1_000', and
// nothing of '.' and 'e3'.
func decimalLength(text string) int {
	start := 0
	if text != "" && (text[0] == '-' || text[0] == '+') {
		start = 1
	}
	if strings.HasPrefix(text[start:], "Infinity") {
		return start + len("Infinity")
	}
	whole := digitsInRadix(text[start:], 10)
	end, fraction := start+whole, 0
	if end < len(text) && text[end] == '.' {
		if fraction = digitsInRadix(text[end+1:], 10); whole+fraction > 0 {
			end += 1 + fraction
		}
	}
	if whole+fraction == 0 {
		return 0
	}
	if end < len(text) && (text[end] == 'e' || text[end] == 'E') {
		exponent := end + 1
		if exponent < len(text) && (text[exponent] == '-' || text[exponent] == '+') {
			exponent++
		}
		if digits := digitsInRadix(text[exponent:], 10); digits > 0 {
			end = exponent + digits
		}
	}
	return end
}

// numberFromText is `Number(text)`: the whole text has to be a number, and an
// empty one is 0.
func numberFromText(text string) (float64, bool) {
	text = strings.TrimFunc(text, isJSSpace)
	if text == "" {
		return 0, true
	}
	if len(text) > 2 && text[0] == '0' {
		// Without a sign: `-0x10` is no number to JavaScript.
		radix := 0
		switch text[1] {
		case 'x', 'X':
			radix = 16
		case 'o', 'O':
			radix = 8
		case 'b', 'B':
			radix = 2
		}
		if digits := text[2:]; radix != 0 {
			if digitsInRadix(digits, radix) != len(digits) {
				return math.NaN(), false
			}
			return digitsValue(digits, radix), true
		}
	}
	if decimalLength(text) != len(text) {
		return math.NaN(), false
	}
	return decimalNumber(text), true
}

// parseFloatText is `parseFloat(text)`: the number a text starts with, so
// '12px' is 12.
func parseFloatText(text string) float64 {
	text = strings.TrimLeftFunc(text, isJSSpace)
	end := decimalLength(text)
	if end == 0 {
		return math.NaN()
	}
	return decimalNumber(text[:end])
}

// decimalNumber reads what decimalLength found. Too large a number is
// infinite, which strconv answers beside its range error.
func decimalNumber(text string) float64 {
	number, _ := strconv.ParseFloat(text, 64)
	return number
}

// parseIntText is `parseInt(text, radix)`: the whole number a text starts
// with. Radix 0 is none given: 16 after 0x, else 10.
func parseIntText(text string, radix int) float64 {
	text = strings.TrimLeftFunc(text, isJSSpace)
	sign := 1.0
	if text != "" && (text[0] == '-' || text[0] == '+') {
		if text[0] == '-' {
			sign = -1
		}
		text = text[1:]
	}
	if radix != 0 && (radix < 2 || radix > 36) {
		return math.NaN()
	}
	if (radix == 0 || radix == 16) && len(text) >= 2 && text[0] == '0' && (text[1] == 'x' || text[1] == 'X') {
		text, radix = text[2:], 16
	}
	if radix == 0 {
		radix = 10
	}
	end := digitsInRadix(text, radix)
	if end == 0 {
		return math.NaN()
	}
	return sign * digitsValue(text[:end], radix)
}

// digitsInRadix is how many digits of a radix a text starts with.
func digitsInRadix(text string, radix int) int {
	end := 0
	for end < len(text) && isDigitInRadix(text[end], radix) {
		end++
	}
	return end
}

// digitsValue is the nearest number to a row of digits.
func digitsValue(digits string, radix int) float64 {
	if radix == 10 {
		return decimalNumber(digits)
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return 0
	}
	// Longer than the largest number written in ones and zeros. Reading a
	// megabyte of digits only to call it infinite would take seconds.
	if len(digits) > 1024 {
		return math.Inf(1)
	}
	whole, _ := new(big.Int).SetString(digits, radix)
	number, _ := new(big.Float).SetInt(whole).Float64()
	return number
}

// toInt32 is how JavaScript reads a radix: whole, and wrapped at 32 bits.
func toInt32(value any) int {
	number, _ := toNumber(value)
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return 0
	}
	return int(int32(uint32(int64(math.Mod(math.Trunc(number), 1<<32)))))
}
