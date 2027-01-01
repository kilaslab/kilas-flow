package goja

import "testing"

// What Node.js 22 answers.
func TestRegexpsLikeNode(t *testing.T) {
	for code, want := range map[string]string{
		// An empty match right behind another one.
		`"foo".match(/o*/g)`:                           `["","oo",""]`,
		`"foo".replace(/o*/g, "x")`:                    `"xfxx"`,
		`"foo".replaceAll(/_*/g, "x")`:                 `"xfxoxox"`,
		`"aab".replace(/a*/g, "-")`:                    `"--b-"`,
		`"éaé1".replace(/é*/gu, "-")`:                  `"--a--1-"`,
		`"foo bar".replace(/\b|o+/g, "|")`:             `"|f|| |bar|"`,
		`"ab\nab".replace(/$|b/gm, "|")`:               `"a||\na||"`,
		`"a1b".replace(/(\d)?/g, "[$1]")`:              `"[]a[1][]b[]"`,
		`"foo".replace(/o*/gy, "x")`:                   `"xfxx"`,
		`"a1é".replace(/\d*/gyu, "x")`:                 `"xaxxéx"`,
		`[..."foo".matchAll(/o*/g)].map(m => m.index)`: `[0,1,3]`,
		`"a b a".replace(/a(?= |$)/u, "x")`:            `"x b a"`,
		`"é a a".replace(/a(?= |$)/u, "x")`:            `"é x a"`,
		`"bé1".replace(/\d/yu, "x")`:                   `"bé1"`,
		// Nothing is split off between two parts that touch.
		`"a1b2".split(/\d*/)`:      `["a","b",""]`,
		`"é1b".split(/\d*/)`:       `["é","b"]`,
		`"a11b".split(/(?=x)|1*/)`: `["a","b"]`,
		`"foo".split(/o*/)`:        `["f",""]`,
		`",,".split(/,/)`:          `["","",""]`,
		// Properties of characters.
		`"héllo wörld".match(/\p{L}+/gu)`:                           `["héllo","wörld"]`,
		`"añb2 c".replace(/[^\p{L}\d]/gu, "")`:                      `"añb2c"`,
		`"añb2 c".match(/[\p{L}\p{Nd}_-]+/u)[0]`:                    `"añb2"`,
		`"Ébc".match(/^\p{Lu}\P{Lu}+$/u)[0]`:                        `"Ébc"`,
		`/^\p{Lu}$/iu.test("é")`:                                    `true`,
		`"日本 ab".match(/\p{Script=Han}+|\p{sc=Latn}+/gu)`:           `["日本","ab"]`,
		`"ok 👍🏽!".replace(/\p{Emoji_Presentation}|\p{EMod}/gu, "")`: `"ok !"`,
		`"1é".match(/(?=\p{Alphabetic})./u)[0]`:                     `"é"`,
		`/\p{L}/.test("p{L}")`:                                      `true`,
		`/\p{Lu}/u.source`:                                          `"\\p{Lu}"`,
	} {
		got, err := New().RunString("JSON.stringify(" + code + ")")
		if err != nil {
			t.Errorf("%s: %v", code, err)
		} else if got.String() != want {
			t.Errorf("%s = %s, want %s", code, got, want)
		}
	}
	for _, pattern := range []string{`\\p{Nope}`, `\\pL`, `\\p{L`, `\\p{Script=Nope}`, `\\p{scx=Latn}`, `[\\p{L}-z]`, `[a-\\p{L}]`, `\\p{L}(`} {
		got, err := New().RunString(`try { new RegExp("` + pattern + `", "u"); "none" } catch (e) { e.name }`)
		if err != nil || got.String() != "SyntaxError" {
			t.Errorf("/%s/u: %v %v, want a SyntaxError", pattern, got, err)
		}
	}
}

func TestPropertiesCoverTheCharactersTheyShould(t *testing.T) {
	for name, want := range map[string]int{ // Counted with Node.js 22.
		"Any": 0x110000, "ASCII": 128, "Nope": 0,
		"L": 145672, "Lu": 1886, "Cn": 814730, "Script=Han": 103351, "Alphabetic": 147421, "Lowercase": 2595, "White_Space": 25, "ID_Start": 145916, "ID_Continue": 149240, "Emoji": 1438, "Extended_Pictographic": 2848, "Default_Ignorable_Code_Point": 4174, "Grapheme_Base": 157494, "Math": 2322, "Assigned": 299382,
	} {
		ranges, _ := propertyRanges(name)
		count := 0
		for i := 0; i < len(ranges); i += 2 {
			count += int(ranges[i+1]-ranges[i]) + 1
		}
		if count != want {
			t.Errorf("%s has %d characters, want %d", name, count, want)
		}
	}
}
