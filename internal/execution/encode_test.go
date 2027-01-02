package execution

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

type spelledName string

func encodesAsRedact(t *testing.T, encoder *ItemEncoder, object map[string]any) {
	t.Helper()
	items := []workflow.Item{{JSON: object}}
	input, output := workflow.NodeInput{"main": items}, workflow.NodeOutput{items, {}}
	outputs := map[string]workflow.NodeOutput{"n1": output, "a": nil, "secret": output}
	for name, check := range map[string]struct {
		value  any
		encode func() (Redacted, error)
	}{
		"input":   {input, func() (Redacted, error) { return encoder.Input(input) }},
		"output":  {output, func() (Redacted, error) { return encoder.Output(output) }},
		"outputs": {outputs, func() (Redacted, error) { return encoder.Outputs(outputs) }},
	} {
		plain, err := json.Marshal(check.value)
		got, gotErr := check.encode()
		if (err == nil) != (gotErr == nil) {
			t.Fatalf("%s of %#v: encoder error = %v, json.Marshal error = %v", name, object, gotErr, err)
		}
		if err != nil {
			continue
		}
		if want := Redact(plain); !bytes.Equal(got.JSON(), want) {
			t.Fatalf("%s of %#v\n got %s\nwant %s", name, object, got.JSON(), want)
		}
	}
}

func TestItemEncoderMatchesRedact(t *testing.T) {
	t.Parallel()
	shared := map[string]any{"token": "secret", "z": 1.0}
	encoder := &ItemEncoder{}
	for _, object := range []map[string]any{
		nil, {}, shared, {"again": shared, "list": []any{shared, nil, []any(nil), map[string]any(nil)}},
		{"b": 1.0, "a": -1.0, "c": 1e15, "d": 1e21, "e": 1.5e-7, "f": math.Copysign(0, -1), "g": 0.1, "h": -1e15, "i": float64(1 << 53)},
		{"text": "a<b>&\"\\\n\r\t\b\f\x00\x1f\x7f é \u2028\u2029 \xff 😀", "<&>": "k", "\xff": 1.0},
		{"Authorization": "Bearer x", "X-Api-Key": map[string]any{"deep": 1.0}, "to\u212aen": "kelvin", "passwords": "kept"},
		{"name": "Authorization", "value": "secret"}, {"name": "customer", "value": "kept"},
		{"NAME": "cookie", "Value": []any{"secret"}, "v-a-l-u-e": "secret", "other": "kept"},
		{"name": map[string]any{"name": "token", "value": "secret"}, "value": "kept"},
		{"name": spelledName("token"), "value": "secret"}, {"name": json.Number("1"), "value": "kept"},
		{"typed": map[string]string{"password": "secret", "b": "kept"}, "ints": []int{1, 2}, "n": json.Number("12345678901234567890"), "i": 7, "i64": int64(8), "f32": float32(0.1), "s": []string{"<"}},
		{"nan": math.NaN()}, {"inf": []any{math.Inf(1)}}, {"channel": make(chan int)},
	} {
		encodesAsRedact(t, encoder, object)
	}

	whole := []workflow.Item{{
		JSON:   shared,
		Binary: map[string]workflow.BinaryRef{"token": {ID: "1"}, "photo": {ID: "b<1", FileName: "a.png", MediaType: "image/png", Size: 3}},
		Paired: &workflow.PairedItem{SourceNodeID: "n\"1", SourcePort: "main", RunIndex: 2, ItemIndex: 3, Lost: true,
			Parent: &workflow.PairedItem{SourceNodeID: "p"}, From: []workflow.ItemRef{{NodeID: "a", Port: "b", Output: 1, Run: 2, Index: 3}, {}}, Between: &[]string{"c", `d"`}, Shared: true},
	}, {}}
	// Rows next to each other may be of one file, of others or of none.
	one, other := workflow.BinaryRef{ID: "1", FileName: "rows.csv"}, workflow.BinaryRef{ID: "2", FileName: "rows.csv"}
	for _, files := range []map[string]workflow.BinaryRef{{"data": one}, {"data": one}, {"data": other}, {}, {"data": other}, {"token": other}, {"token": one}, {"data": one, "more": other}, nil, {"data": one}} {
		whole = append(whole, workflow.Item{JSON: map[string]any{}, Binary: files})
	}
	for _, input := range []workflow.NodeInput{nil, {}, {"main": whole, "ai": nil, "token": whole, "empty": {}}} {
		plain, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := encoder.Input(input)
		if err != nil || !bytes.Equal(got.JSON(), Redact(plain)) {
			t.Errorf("Input(%v)\n got %s, %v\nwant %s", input, got.JSON(), err, Redact(plain))
		}
	}
	if got, err := encoder.Output(nil); err != nil || string(got.JSON()) != "null" {
		t.Errorf("Output(nil) = %s, %v, want null", got.JSON(), err)
	}
}

// An encoder lets go of what it wrote instead of holding a second trace.
func TestItemEncoderIsBounded(t *testing.T) {
	t.Parallel()
	encoder := &ItemEncoder{}
	for range 40 {
		object := map[string]any{"text": strings.Repeat("x", 1<<20)}
		if _, err := encoder.Output(workflow.NodeOutput{{{JSON: object}}}); err != nil {
			t.Fatal(err)
		}
		if encoder.held > encoderHeldBytes || len(encoder.written) > 8 {
			t.Fatalf("holds %d bytes of %d objects", encoder.held, len(encoder.written))
		}
	}
}

// Objects whose keys differ from the last ones at every level are written once
// each and not once per level above them: that would take years here.
func TestItemEncoderWritesEachLevelOnce(t *testing.T) {
	t.Parallel()
	chain := func(last string) map[string]any {
		object := map[string]any{"end": 1.0}
		for range 200 {
			object = map[string]any{"a": object, "b": map[string]any{"a": 0.0, "b": 0.0, "z": 0.0}, last: 0.0}
		}
		return object
	}
	encodesAsRedact(t, &ItemEncoder{}, map[string]any{"body": []any{chain("z"), chain("y"), chain("z")}})
}

// What encoding/json could not read back is refused, and so is data that
// contains itself, which would never end.
func TestItemEncoderRefusesBottomlessData(t *testing.T) {
	t.Parallel()
	nested := func(levels int) map[string]any {
		var value any
		for range levels {
			value = []any{value}
		}
		return map[string]any{"v": value}
	}
	cycle := map[string]any{}
	cycle["again"] = []any{cycle}
	encoder := &ItemEncoder{}
	for name, object := range map[string]map[string]any{"deep": nested(encoderNesting), "cycle": cycle} {
		if _, err := encoder.Output(workflow.NodeOutput{{{JSON: object}}}); err == nil {
			t.Errorf("%s: encoded without an error", name)
		}
	}
	got, err := encoder.Outputs(map[string]workflow.NodeOutput{"n": {{{JSON: nested(encoderNesting - 1)}}}})
	if err != nil || !json.Valid(got.JSON()) {
		t.Errorf("the deepest data allowed: error %v, valid %v", err, err == nil && json.Valid(got.JSON()))
	}
}

func TestRedactOnceTrustsOnlyTheSameText(t *testing.T) {
	t.Parallel()
	encoder := &ItemEncoder{}
	clean, err := encoder.Output(workflow.NodeOutput{{{JSON: map[string]any{"a": 1.0}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := RedactOnce(clean.JSON(), clean); !clean.Is(got) {
		t.Error("a redacted text was redacted again")
	}
	replaced := json.RawMessage(`{"token":"secret"}`)
	for _, already := range []Redacted{clean, {}} {
		if got := string(RedactOnce(replaced, already)); strings.Contains(got, "secret") {
			t.Errorf("a text that replaced the redacted one kept its credential: %s", got)
		}
	}
}

func FuzzItemEncoderMatchesRedact(f *testing.F) {
	for _, seed := range redactScanSeeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		var value any
		if json.Unmarshal([]byte(text), &value) != nil {
			return
		}
		// The second time the first one's keys are remembered.
		encoder := &ItemEncoder{}
		encodesAsRedact(t, encoder, map[string]any{"v": value, text: value})
		encodesAsRedact(t, encoder, map[string]any{text: []any{value, map[string]any{"v": value}}, "w": value})
	})
}

func BenchmarkItemEncoder(b *testing.B) {
	items := make([]workflow.Item, 1000)
	for index := range items {
		items[index].JSON = map[string]any{"id": float64(index), "name": "customer", "price": 12.5, "tags": []any{"a", "b"}}
	}
	output := workflow.NodeOutput{items}
	b.Run("encoder", func(b *testing.B) {
		for b.Loop() {
			_, _ = (&ItemEncoder{}).Output(output)
		}
	})
	b.Run("marshal and redact", func(b *testing.B) {
		for b.Loop() {
			plain, _ := json.Marshal(output)
			Redact(plain)
		}
	})
}

// An object that stands several times in one text, or in one that was given up
// halfway, is written as it is each time.
func TestAnObjectThatComesAgainIsWrittenAgain(t *testing.T) {
	encoder := &ItemEncoder{}
	shared := map[string]any{"password": "secret", "text": strings.Repeat("long ", 2000)}
	item := workflow.Item{JSON: shared}
	want, err := (&ItemEncoder{}).Output(workflow.NodeOutput{{{JSON: maps.Clone(shared)}, {JSON: maps.Clone(shared)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.Output(workflow.NodeOutput{{item, {JSON: map[string]any{"bad": math.NaN()}}}}); err == nil {
		t.Fatal("a value JSON cannot carry was written")
	}
	var texts []Redacted
	for range 3 {
		got, err := encoder.Output(workflow.NodeOutput{{item, item}})
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, got)
		// Another text of the same buffer in between.
		if _, err := encoder.Output(workflow.NodeOutput{{{JSON: map[string]any{"x": strings.Repeat("y", 30_000)}}}}); err != nil {
			t.Fatal(err)
		}
	}
	for at, got := range texts {
		if string(got.JSON()) != string(want.JSON()) {
			t.Errorf("text %d is %.80q, want %.80q", at, got.JSON(), want.JSON())
		}
		if room := cap(got.JSON()) - len(got.JSON()); room > len(got.JSON())/8 {
			t.Errorf("text %d keeps %d bytes of room", at, room)
		}
	}
}

type panicking struct{}

func (panicking) MarshalJSON() ([]byte, error) { panic("a bug") }

// A value that panics as it is written is caught by whoever writes the run,
// who goes on with the same encoder: an object the first text held in part must
// be whole in the next.
func TestTheEncoderGoesOnAfterAPanic(t *testing.T) {
	encoder := &ItemEncoder{}
	shared := map[string]any{"id": 7.0, "token": "secret"}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was kept from the caller")
			}
		}()
		_, _ = encoder.Output(workflow.NodeOutput{{{JSON: shared}, {JSON: map[string]any{"z": map[string]any{"bad": panicking{}}}}}})
	}()
	got, err := encoder.Output(workflow.NodeOutput{{{JSON: map[string]any{"first": true}}, {JSON: shared}}})
	want, _ := (&ItemEncoder{}).Output(workflow.NodeOutput{{{JSON: map[string]any{"first": true}}, {JSON: shared}}})
	if err != nil || string(got.text) != string(want.text) {
		t.Errorf("got %s, %v, want %s", got.text, err, want.text)
	}
}

// What a large text is written into is handed out, not copied: a run's data may
// be a good part of what the server has.
func TestALargeTextIsNotCopied(t *testing.T) {
	const size = 16 << 20
	output := workflow.NodeOutput{{{JSON: map[string]any{"text": strings.Repeat("x", size)}}}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	text, err := (&ItemEncoder{}).Output(output)
	runtime.ReadMemStats(&after)
	if err != nil || len(text.JSON()) < size {
		t.Fatalf("Output() = %d bytes, %v", len(text.JSON()), err)
	}
	if took := after.TotalAlloc - before.TotalAlloc; took > size*3/2 {
		t.Errorf("writing %d bytes took %d", size, took)
	}
	// Room that is not needed is given back.
	if roomy := cut(make([]byte, size, 2*size)); cap(roomy) > size+size/4 {
		t.Errorf("a text of %d bytes keeps %d", size, cap(roomy))
	}
}

// Rows of a table say more about where they come from than they hold. Their text
// was taken for half as long as it is, so the room made for it ran out, and it
// was copied again and again on the way to its length.
func TestTheLengthOfManySmallItemsIsKnown(t *testing.T) {
	origin := &workflow.PairedItem{SourceNodeID: "hook", From: []workflow.ItemRef{{NodeID: "hook", Port: "main"}}}
	files := func(id string) map[string]workflow.BinaryRef {
		return map[string]workflow.BinaryRef{"data": {ID: "bin_5f0f5c1e-7f0b-4b3c-8d0c-" + id, FileName: "customers.csv", MediaType: "text/csv", Size: 1390000}}
	}
	fileOfAll := files("0d1f8f9a2b3c")
	for name, paired := range map[string]func(int) *workflow.PairedItem{
		"no origin":       func(int) *workflow.PairedItem { return nil },
		"rows of a file":  func(int) *workflow.PairedItem { return nil },
		"a file for each": func(int) *workflow.PairedItem { return nil },
		"one": func(index int) *workflow.PairedItem {
			return &workflow.PairedItem{SourceNodeID: "rows", ItemIndex: index}
		},
		"one of a fan-out": func(index int) *workflow.PairedItem {
			return &workflow.PairedItem{SourceNodeID: "5f0f5c1e-7f0b-4b3c-8d0c-0d1f8f9a2b3c", SourcePort: "main", ItemIndex: index, Parent: origin,
				From: []workflow.ItemRef{{NodeID: "5f0f5c1e-7f0b-4b3c-8d0c-0d1f8f9a2b3c", Port: "main", Index: index}}}
		},
	} {
		items := make([]workflow.Item, 60_000)
		for index := range items {
			items[index] = workflow.Item{JSON: map[string]any{"id": float64(index), "name": "name", "text": strings.Repeat("x", 50)}, Paired: paired(index)}
			switch name {
			case "rows of a file":
				items[index].Binary = fileOfAll
			case "a file for each":
				items[index].Binary = files(fmt.Sprintf("%012d", index))
			}
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		text, err := (&ItemEncoder{}).Output(workflow.NodeOutput{items})
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		length := int64(len(text.JSON()))
		if counted := runmemory.Text(items); counted < length*95/100 || counted > length*130/100 {
			t.Errorf("%s: %d bytes are taken for %d", name, length, counted)
		}
		// Beside the text there is what the encoder knows of 60,000 objects.
		most := length*2 + 16<<20
		if name == "a file for each" {
			most += 60_000 * 1024
		}
		if took := int64(after.TotalAlloc - before.TotalAlloc); took > most {
			t.Errorf("%s: writing %d bytes took %d", name, length, took)
		}
	}
}
