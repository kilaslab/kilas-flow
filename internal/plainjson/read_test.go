package plainjson

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const deep = 100

// texts are the shapes JSON has, and what looks like JSON and is not.
var texts = []string{
	`null`, `true`, `false`, `nul`, `truE`, `nullx`, ``, ` `, `[]`, `{}`, `[ ]`, `{ }`, ` [ 1 , 2 ] `, "\t{\n\"a\"\r: 1 }\n",
	`[1,]`, `[,1]`, `[1 2]`, `[1`, `[`, `{`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `{"a":1,}`, `{"a" 1}`, `{a:1}`, `{1:1}`, `{"a":1 "b":2}`, `]`, `}`, `[}`, `{]`,
	`[1]x`, `[1] []`, `1 2`, "[1]\x00", "\ufeff[1]", "[\v1]", "[\u00a01]", `[1,/*x*/2]`, `NaN`, `Infinity`,
	`0`, `-0`, `-0.0`, `0.0`, `00`, `01`, `-01`, `-`, `+1`, `.5`, `5.`, `-.5`, `1.5`, `1e5`, `1E+5`, `1e-5`, `1e`, `1e+`, `1.e5`, `0e0`, `0x10`, `1_000`, `-1.25e-3`,
	`0.1`, `0.3`, `1.005`, `123456789012345`, `1234567890123456`, `9007199254740993`, `12345678901234567890`, `0.000001`, `0.0000001`, `1e21`, `1e400`, `-1e400`, `1e-400`, `4.35`, `99999999999999.9`, `0.123456789012345`, `0.00000000000001`,
	`""`, `"a"`, `"`, `"a`, `"\"`, `"\"a\""`, `"\\\/\b\f\n\r\t"`, `"\x"`, `"\u00e9"`, `"\u00E9x"`, `"\u00g9"`, `"\u00"`, `"\u"`, `"\`, `"\ud83d\ude00"`, `"a\ud83d\ude00b"`,
	`"\ud83d"`, `"\ud83dx"`, `"\ud83d\n"`, `"\ud83d\u0041"`, `"\ude00\ud83d"`, `"\ud83d\ud83d\ude00"`, `"\ud83d\u"`, `"\ud83d\`, `"\u0000"`, `"\ufffd"`, `"\uffff"`, `"\ud83d\ufffd"`,
	"\"\x01\"", "\"a\nb\"", "\"\\n\x01\"", "\"\x7f\"", "\"é漢😀\"", "\"\\né漢😀\"", "\"\xff\"", "\"a\xc3\"", "\"\\n\xff\"", "\"\xed\xa0\x80\"", "\"\u2028<&>\"",
	`{"a":1,"a":2}`, `{"a":{"x":1},"a":{"y":2}}`, `{"a":[1,2,3],"a":[4]}`, `{"a":{"x":1},"a":null}`, `{"a":1,"A":2}`, `{"\u0061":1,"a":2}`, `{"":1}`, "{\"\xff\":1,\"\ufffd\":2}", `{"a\n":1}`,
	`[{"a":1,"b":2},{"a":3,"b":4},{"b":5},{},{"a":1,"b":2,"c":3},null,[],{"a":{"a":1}}]`,
	`{"same":"same","list":["same","same"],"other":{"same":"same"}}`,
	strings.Repeat("[", deep) + strings.Repeat("]", deep), strings.Repeat("[", deep+1) + strings.Repeat("]", deep+1),
	strings.Repeat(`{"a":`, deep) + "1" + strings.Repeat("}", deep), strings.Repeat(`{"a":`, deep+1) + "1" + strings.Repeat("}", deep+1), strings.Repeat(`[{"a":`, deep), strings.Repeat("[", 1_000_000),
}

// compare holds what Read makes of a text against what encoding/json does.
func compare(t *testing.T, text string) (read bool) {
	t.Helper()
	got, read := Read([]byte(text), deep)
	if !read {
		return false
	}
	var want any
	if err := json.Unmarshal([]byte(text), &want); err != nil {
		t.Errorf("read %.200q, which encoding/json refuses: %v", text, err)
	} else if !same(got, want) {
		t.Errorf("read %.200q as %#v, want %#v", text, got, want)
	}
	return true
}

func TestUnmarshalLeavesTheRestToEncodingJSON(t *testing.T) {
	for _, text := range append([]string{strings.Repeat("[", 5000) + strings.Repeat("]", 5000)}, texts...) {
		got, err := Unmarshal([]byte(text))
		var want any
		if wantErr := json.Unmarshal([]byte(text), &want); (err == nil) != (wantErr == nil) || err != nil && err.Error() != wantErr.Error() {
			t.Errorf("reading %.200q: %v, encoding/json: %v", text, err, wantErr)
		} else if err == nil && !reflect.DeepEqual(got, want) {
			t.Errorf("read %.200q as %#v, want %#v", text, got, want)
		}
	}
}

// same is reflect.DeepEqual that tells 0 from -0.
func same(one, other any) bool {
	if !reflect.DeepEqual(one, other) {
		return false
	}
	return fmt.Sprintf("%#v", one) == fmt.Sprintf("%#v", other)
}

func TestReadMakesWhatEncodingJSONMakes(t *testing.T) {
	for _, text := range texts {
		compare(t, text)
		compare(t, "["+text+"]")
		compare(t, `{"a":[{"b":`+text+`}]}`)
	}
}

// What an ordinary body holds is not left to encoding/json, and neither is a deeper one
// read.
func TestReadReadsOrdinaryTexts(t *testing.T) {
	for _, text := range []string{
		`null`, ` [ 1 , -2.5 , 1e5 , 12345678901234567890 ] `, `{"a":{"b":[true,false,null]},"c":"d"}`, `"\"\\\/\b\f\n\r\t\u00e9\ud83d\ude00é漢😀"`,
		strings.Repeat("[", deep) + strings.Repeat("]", deep), strings.Repeat(`{"a":`, deep) + "1" + strings.Repeat("}", deep),
	} {
		if !compare(t, text) {
			t.Errorf("did not read %.200q", text)
		}
	}
	for _, text := range []string{strings.Repeat("[", deep+1) + strings.Repeat("]", deep+1), strings.Repeat(`[{"a":`, deep/2) + "[]" + strings.Repeat("}]", deep/2), strings.Repeat("[", 10_000_000)} {
		if compare(t, text) {
			t.Errorf("read %.20q, nested %d deep", text, strings.Count(text, "[")+strings.Count(text, "{"))
		}
	}
}

func TestReadGivesNumbersTheirNearestValue(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 300_000 {
		digits := fmt.Sprint(random.Int64N(int64(math.Pow10(1 + random.IntN(18)))))
		if point := random.IntN(len(digits) + 1); point > 0 && point < len(digits) {
			digits = digits[:point] + "." + digits[point:]
		} else if point == 0 {
			digits = "0." + strings.Repeat("0", random.IntN(4)) + digits
		}
		if random.IntN(4) == 0 {
			digits += fmt.Sprintf("e%d", random.IntN(40)-20)
		}
		if random.IntN(2) == 0 {
			digits = "-" + digits
		}
		if !compare(t, digits) {
			t.Fatalf("did not read %s", digits)
		}
	}
}

// Texts with a few bytes changed, moved or left out, and values of every shape.
func TestReadAgreesOnChangedTexts(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	const letters = "{}[]\",:\\ueE+-.0123456789 \n\tntfalsru/bd\x00\x1f\x7f\x80\xc3\xa9\xed\xa0\xff"
	read := 0
	for round := range 450_000 {
		var text []byte
		if round%3 == 0 {
			text, _ = json.Marshal(value(random, 5))
		} else if text = []byte(texts[random.IntN(len(texts))]); len(text) > 2000 {
			continue
		}
		for range random.IntN(4) {
			at := random.IntN(len(text) + 1)
			switch letter := letters[random.IntN(len(letters))]; random.IntN(4) {
			case 0:
				text = append(text[:at:at], append([]byte{letter}, text[at:]...)...)
			case 1:
				if at < len(text) {
					text[at] = letter
				}
			case 2:
				text = append(text[:at:at], text[min(len(text), at+1+random.IntN(3)):]...)
			case 3:
				from := random.IntN(len(text) + 1)
				text = append(text[:at:at], text[from:]...)
			}
		}
		if compare(t, string(text)) {
			read++
		}
	}
	if read < 100_000 {
		t.Errorf("read %d of the texts, too few to say anything", read)
	}
}

func value(random *rand.Rand, depth int) any {
	kind := random.IntN(7)
	if depth == 0 {
		kind = random.IntN(5)
	}
	switch kind {
	case 0:
		return nil
	case 1:
		return random.IntN(2) == 0
	case 2:
		return random.NormFloat64() * math.Pow10(random.IntN(40)-20)
	case 3:
		return random.IntN(1000)
	case 4:
		symbols := []string{"a", "name", " ", "\"", "\\", "\n", "\x01", "é", "漢", "😀", "\u2028", "<", strings.Repeat("long ", 10)}
		text := ""
		for range random.IntN(5) {
			text += symbols[random.IntN(len(symbols))]
		}
		return text
	case 5:
		list := make([]any, random.IntN(5))
		for index := range list {
			list[index] = value(random, depth-1)
		}
		return list
	default:
		fields := map[string]any{}
		for range random.IntN(5) {
			fields[[]string{"id", "name", "a\"b", "é", ""}[random.IntN(5)]] = value(random, depth-1)
		}
		return fields
	}
}

// A value is the reader's own: what becomes of the text does not change it, and rows do
// not share what a step may change.
func TestReadKeepsNothingOfTheText(t *testing.T) {
	text := []byte(`[{"name":"one","note":"a\nb","long":"` + strings.Repeat("x", 100) + `"},{"name":"one","list":[]},{"name":"one","list":[]}]`)
	value, ok := Read(text, deep)
	if !ok {
		t.Fatal("did not read the text")
	}
	before := fmt.Sprintf("%#v", value)
	clear(text)
	if after := fmt.Sprintf("%#v", value); after != before {
		t.Errorf("the value was %s and is now %s", before, after)
	}
	rows := value.([]any)
	rows[1].(map[string]any)["name"] = "two"
	if name := rows[2].(map[string]any)["name"]; name != "one" {
		t.Errorf("the next row's name became %v", name)
	}
}

// The memory limit of a server counts on what reading a body takes.
func TestReadTakesNoMoreMemoryThanEncodingJSON(t *testing.T) {
	var names, texts, rows strings.Builder
	for index := range 20_000 {
		fmt.Fprintf(&names, `"name%d":%d,`, index, index)
		fmt.Fprintf(&texts, `"\u00e9\n%d",`, index)
		fmt.Fprintf(&rows, `{"id":%d,"status":"paid","name":"customer %d","total":%d.5},`, index, index, index)
	}
	// Every other row has many fields, and the ones between them none.
	uneven := strings.Repeat(`{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1,"g":1,"h":1,"i":1,"j":1},{},`, 10_000)
	for name, text := range map[string]string{
		"names": "{" + names.String() + `"x":1}`, "texts": "[" + texts.String() + "1]", "rows": "[" + rows.String() + "1]", "uneven": "[" + uneven + "1]",
		"long text": `["\n` + strings.Repeat("x", 1_000_000) + `"]`, "numbers": "[" + strings.Repeat("1,", 100_000) + "1]", "empty lists": "[" + strings.Repeat("[],", 100_000) + "1]", "empty objects": "[" + strings.Repeat("{},", 100_000) + "1]",
	} {
		took := allocated(func() {
			if _, ok := Read([]byte(text), deep); !ok {
				t.Fatalf("%s: not read", name)
			}
		})
		wants := allocated(func() {
			var value any
			if err := json.Unmarshal([]byte(text), &value); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%s: %d KB, encoding/json %d KB", name, took/1024, wants/1024)
		// The names are kept a second time, up to a limit.
		if took > wants*11/10+100<<10 {
			t.Errorf("%s takes %d KB, encoding/json %d KB", name, took/1024, wants/1024)
		}
	}
}

func allocated(work func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A row is not to keep the room of a wider one before it, which nobody counts.
func TestReadKeepsNoMoreMemoryThanEncodingJSON(t *testing.T) {
	keeps := func(read func() any) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		value := read()
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(value)
		return after.HeapAlloc - before.HeapAlloc
	}
	for _, fields := range []int{10, 15, 114, 1000} {
		var wide strings.Builder
		for index := range fields {
			fmt.Fprintf(&wide, `"%d":0,`, index)
		}
		for _, next := range []string{`"a":1`, strings.TrimSuffix(wide.String()[:wide.Len()/2], ",")} {
			if next = next[:strings.LastIndex(next, ":")] + ":0"; !json.Valid([]byte("{" + next + "}")) {
				t.Fatal(next)
			}
			text := []byte("[" + strings.Repeat("{"+wide.String()+`"x":0},{`+next+"},", 200_000/fields) + "0]")
			got := keeps(func() any { value, _ := Read(text, deep); return value })
			want := keeps(func() any { var value any; _ = json.Unmarshal(text, &value); return value })
			if got > want*21/20+100<<10 {
				t.Errorf("rows of %d fields and {%.20s…}: %d KB are kept, encoding/json %d KB", fields, next, got/1024, want/1024)
			}
		}
	}
}
