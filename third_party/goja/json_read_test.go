package goja

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"unsafe"
)

// jsonTexts makes documents, among them odd ones and broken ones.
type jsonTexts struct{ *rand.Rand }

func (t jsonTexts) pick(texts ...string) string { return texts[t.IntN(len(texts))] }

func (t jsonTexts) blank() string {
	if t.IntN(4) > 0 {
		return ""
	}
	return t.pick(" ", "\t", "\n", "\r\n  ")
}

func (t jsonTexts) str() string {
	var out strings.Builder
	for range t.IntN(6) {
		out.WriteString(t.pick("a", "name", "Zoë", "日本", "😀", " ", "/", `\/`, `\"`, `\\`, `\b\f\n\r\t`, `\u0041`, `\u00e9`, `\ud83d\ude00`,
			`\ud83d`, `\ude00`, `\ud83d\u0041`, `\ud83dx`, `\uD83D\uD83D\uDE00`, `\u0000`, `\ufeff`, "\u007f", "\u2028", "10", "0"))
	}
	return `"` + out.String() + `"`
}

func (t jsonTexts) name() string {
	if t.IntN(5) == 0 {
		return t.str()
	}
	return t.pick(`"a"`, `"b"`, `"id"`, `"name"`, `"__proto__"`, `"toString"`, `""`, `"10"`, `"2"`, `"4294967295"`, `"01"`, `"long enough"`, `"\u0061"`, `"é"`)
}

func (t jsonTexts) number() string {
	if t.IntN(3) == 0 {
		return t.pick("0", "-0", "-0.0", "0e5", "1E+2", "1e-7", "1.50", "123456789012345", "1234567890123456", "-999999999999999", "9007199254740993",
			"-9007199254740991", "1e308", "5e-324", "1e-400", "0.1", "255", "-256", "-257", "100000000000000000000000")
	}
	return fmt.Sprint(t.IntN(3000) - 1000)
}

func (t jsonTexts) value(depth int) string {
	kind := t.IntN(9)
	if depth <= 0 {
		kind %= 6
	}
	switch kind {
	case 0, 1:
		return t.str()
	case 2, 3:
		return t.number()
	case 4, 5:
		return t.pick("true", "false", "null")
	case 6:
		parts := make([]string, t.IntN(5))
		for i := range parts {
			parts[i] = t.blank() + t.value(depth-1) + t.blank()
		}
		return "[" + strings.Join(parts, ",") + t.blank() + "]"
	default:
		parts := make([]string, t.IntN(12))
		for i := range parts {
			parts[i] = t.blank() + t.name() + t.blank() + ":" + t.blank() + t.value(depth-1) + t.blank()
		}
		return "{" + strings.Join(parts, ",") + t.blank() + "}"
	}
}

func (t jsonTexts) broken(text string) string {
	at := t.IntN(len(text) + 1)
	switch t.IntN(3) {
	case 0:
		return text[:at]
	case 1:
		return text[:at] + t.pick(",", ":", "]", "}", `"`, `\`, "0", ".", "-", "e", "x", "\x01", "\xff", "null", "01", "+1", "1.", ".5", "NaN", "'a'", "//", "\ufeff") + text[at:]
	default:
		return text[:at] + text[min(len(text), at+1+t.IntN(3)):]
	}
}

// sameJSON reports how two parsed documents differ, if they do.
func sameJSON(a, b Value) error {
	left, ok := a.(*Object)
	right, too := b.(*Object)
	if ok != too {
		return fmt.Errorf("%v and %v", a, b)
	}
	if !ok {
		if fmt.Sprintf("%T", a) != fmt.Sprintf("%T", b) || !a.SameAs(b) {
			return fmt.Errorf("%T %v and %T %v", a, a, b, b)
		}
		return nil
	}
	if left.self.className() != right.self.className() || left.Prototype() != right.Prototype() {
		return fmt.Errorf("an %s and an %s", left.self.className(), right.self.className())
	}
	names, others := left.self.stringKeys(true, nil), right.self.stringKeys(true, nil)
	if len(names) != len(others) {
		return fmt.Errorf("properties %v and %v", names, others)
	}
	for i, name := range names {
		if !name.SameAs(others[i]) {
			return fmt.Errorf("properties %v and %v", names, others)
		}
		if err := sameJSON(left.get(name, nil), right.get(name, nil)); err != nil {
			return fmt.Errorf("%v: %w", name, err)
		}
	}
	return nil
}

func TestJSONIsReadAsEncodingJSONReadsIt(t *testing.T) {
	r := New()
	compare := func(text string) (taken, right bool) {
		value, taken := r.readJSON(text)
		var want Value
		failure := r.try(func() { want = r.builtinJSON_decode(text) })
		if taken && failure != nil {
			t.Fatalf("%q was read, and is refused: %v", text, failure)
		}
		if taken {
			if err := sameJSON(value, want); err != nil {
				t.Fatalf("%q: %v", text, err)
			}
		}
		return taken, failure == nil
	}
	random := jsonTexts{rand.New(rand.NewPCG(1, 2))}
	for range 30_000 {
		text := random.blank() + random.value(4) + random.blank()
		if taken, right := compare(text); right && !taken {
			t.Fatalf("%q is left to encoding/json", text)
		}
		compare(random.broken(text))
	}
	for _, text := range []string{"", " ", "[", `{"a"`, `{"a":1,}`, "[1,]", "1 2", "1e400", `"\x"`, `"\u12"`, "tru", "nul", "-", "[]]", "\xef\xbb\xbf1", `"` + "\xc3" + `"`} {
		if taken, right := compare(text); taken || right && text != `"`+"\xc3"+`"` {
			t.Errorf("%q: taken %v, right %v", text, taken, right)
		}
	}
	for _, depth := range []int{jsonDeep - 1, jsonDeep, jsonDeep + 1, 5 * jsonDeep} {
		for _, pair := range [][2]string{{"[", "]"}, {`{"a":`, "}"}} {
			text := strings.Repeat(pair[0], depth) + "1" + strings.Repeat(pair[1], depth)
			if taken, right := compare(text); taken != (depth <= jsonDeep) || !right {
				t.Errorf("%d deep: taken %v, right %v", depth, taken, right)
			}
		}
	}
}

// What a script keeps of a document is all that stays of it.
func TestAShortTextDoesNotKeepTheDocument(t *testing.T) {
	r := New()
	text := `{"short":"abc","long":"` + strings.Repeat("x", 1000) + `"}`
	value, ok := r.readJSON(text)
	if !ok {
		t.Fatal("not read")
	}
	object := value.(*Object).self.(*baseObject)
	for _, piece := range []string{string(object.propNames[0]), string(object.values.at("short").(asciiString))} {
		if sameMemory(text, piece) {
			t.Errorf("%q is a piece of the document", piece)
		}
	}
}

func sameMemory(document, piece string) bool {
	start, at := uintptr(unsafe.Pointer(unsafe.StringData(document))), uintptr(unsafe.Pointer(unsafe.StringData(piece)))
	return at >= start && at < start+uintptr(len(document))
}
