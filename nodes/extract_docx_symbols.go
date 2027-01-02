package nodes

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Word keeps a character of a symbol font as the font's own code: the ticked box of a
// form is character FE of Wingdings. These are the ones that say something in a text.

const (
	boxTicked = "☑"
	boxEmpty  = "☐"

	// symbolUnknown stands for a symbol that is none of these.
	symbolUnknown = "□"
)

// symbolFont is the Symbol font from 20 to 7F, and symbolFontUpper from A0 to FF.
var (
	symbolFont = []rune(" !∀#∃%&∋()∗+,−./" +
		"0123456789:;<=>?" +
		"≅ΑΒΧΔΕΦΓΗΙϑΚΛΜΝΟ" +
		"ΠΘΡΣΤΥςΩΞΨΖ[∴]⊥_" +
		"‾αβχδεφγηιϕκλμνο" +
		"πθρστυϖωξψζ{|}∼□")
	symbolFontUpper = []rune("€ϒ′≤⁄∞ƒ♣♦♥♠↔←↑→↓" +
		"°±″≥×∝∂•÷≠≡≈…⏐⎯↵" +
		"ℵℑℜ℘⊗⊕∅∩∪⊃⊇⊄⊂⊆∈∉" +
		"∠∇®©™∏√⋅¬∧∨⇔⇐⇑⇒⇓" +
		"◊⟨®©™∑⎛⎜⎝⎡⎢⎣⎧⎨⎩⎪" +
		"□⟩∫⌠⎮⌡⎞⎟⎠⎤⎥⎦⎫⎬⎭□")
)

var wingdings = map[rune]rune{
	0x20: ' ', 0x22: '✂', 0x28: '☎', 0x29: '✆', 0x2A: '✉', 0x36: '⌛', 0x37: '⌨', 0x3F: '✍',
	0x41: '✌', 0x43: '👍', 0x44: '👎', 0x45: '☜', 0x46: '☞', 0x47: '☝', 0x48: '☟', 0x4A: '☺', 0x4C: '☹',
	0x51: '✈', 0x52: '☼', 0x54: '❄',
	// Boxes and bullets.
	0x6C: '●', 0x6D: '○', 0x6E: '■', 0x6F: '☐', 0x70: '☐', 0x71: '☐', 0x72: '☐', 0x73: '◆', 0x74: '◆', 0x75: '◆', 0x76: '❖', 0x77: '◆',
	0x78: '☒', 0x9E: '·', 0x9F: '•', 0xA0: '▪', 0xA1: '○', 0xA2: '○', 0xA3: '○', 0xA4: '◉', 0xA5: '◎', 0xA7: '▪', 0xA8: '☐',
	0xAA: '✦', 0xAB: '★', 0xFA: '▫', 0xFB: '✗', 0xFC: '✓', 0xFD: '☒', 0xFE: '☑',
	// Arrows.
	0xD8: '➢', 0xDC: '➲', 0xDF: '←', 0xE0: '→', 0xE1: '↑', 0xE2: '↓', 0xE3: '↖', 0xE4: '↗', 0xE5: '↙', 0xE6: '↘',
	0xE7: '←', 0xE8: '→', 0xE9: '↑', 0xEA: '↓', 0xEB: '↖', 0xEC: '↗', 0xED: '↙', 0xEE: '↘',
	0xEF: '⇦', 0xF0: '⇨', 0xF1: '⇧', 0xF2: '⇩', 0xF3: '⬄', 0xF4: '⇳',
}

var wingdings2 = map[rune]rune{
	0x20: ' ', 0x4F: '✗', 0x50: '✓', 0x51: '☒', 0x52: '☑', 0x53: '☒', 0x54: '☒', 0x96: '•', 0x97: '●', 0x98: '●', 0x99: '○', 0xA2: '■', 0xA3: '☐',
}

func init() {
	for number := rune(0); number < 10; number++ {
		// ① to ⑩ and ❶ to ❿, with the two zeros before them.
		wingdings[0x81+number], wingdings[0x8C+number] = '①'+number, '❶'+number
		wingdings2[0x6A+number], wingdings2[0x75+number] = '①'+number, '❶'+number
	}
	wingdings[0x80], wingdings[0x8B], wingdings2[0x69], wingdings2[0x74] = '⓪', '⓿', '⓪', '⓿'
}

// docxSymbol is a character of a font, given in hexadecimal, as text.
func docxSymbol(font, code string) string {
	number, err := strconv.ParseUint(strings.TrimSpace(code), 16, 32)
	if err != nil || number > unicode.MaxRune {
		return symbolUnknown
	}
	letter := rune(number)
	// Word moves the codes of a symbol font to F000 and up, other programs do not.
	own := letter
	if letter >= 0xF000 && letter <= 0xF0FF {
		own -= 0xF000
	}
	if own <= 0xFF {
		var found rune
		switch strings.ToLower(strings.TrimSpace(font)) {
		case "symbol":
			switch {
			case own >= 0xA0:
				found = symbolFontUpper[own-0xA0]
			case own >= 0x20 && own < 0x80:
				found = symbolFont[own-0x20]
			}
		case "wingdings":
			found = wingdings[own]
		case "wingdings 2":
			found = wingdings2[own]
		case "wingdings 3", "webdings":
		default:
			if own == letter {
				found = letter
			}
		}
		if found == 0 {
			return symbolUnknown
		}
		letter = found
	}
	if !utf8.ValidRune(letter) || unicode.Is(unicode.Co, letter) || unicode.IsControl(letter) {
		return symbolUnknown
	}
	return string(letter)
}

// docxOff reads an on-off value, which is on where it is not given.
func docxOff(value string) bool { return value == "0" || value == "false" || value == "off" }
