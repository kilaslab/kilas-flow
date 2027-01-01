package expression_test

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// The examples of jmespath.org's tutorial and specification, and what its text
// says of the edges.
func TestJMESPathFollowsItsSpecification(t *testing.T) {
	t.Parallel()
	const people = `{"people": [{"first": "James", "age": 30, "tags": ["a", "b"]}, {"first": "Jacob", "age": 20, "tags": ["c"]}, {"first": "Jay", "age": 25}, {"missing": "different"}], "foo": {"bar": "baz"}}`
	for _, c := range []struct{ data, query, want string }{
		{`{"a": {"b": {"c": {"d": "value"}}}}`, "a.b.c.d", `"value"`},
		{`{"a": 1}`, "b", `null`},
		{`{"a": 1}`, "a.b.c", `null`},
		{`{"with space": 1, "a-b": 2}`, `["with space", "a-b"]`, `[1,2]`},
		{`{"ab\"c": 1}`, `"ab\"c"`, `1`},
		{`["a", "b", "c"]`, "[1]", `"b"`},
		{`["a", "b", "c"]`, "[-1]", `"c"`},
		{`["a", "b", "c"]`, "[5]", `null`},
		{`{"a": {"b": [{"c": 1}]}}`, "a.b[0].c", `1`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[0:5]", `[0,1,2,3,4]`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[:5]", `[0,1,2,3,4]`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[::2]", `[0,2,4,6,8]`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[::-1]", `[9,8,7,6,5,4,3,2,1,0]`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[8:2:-3]", `[8,5]`},
		{`[0,1,2,3,4,5,6,7,8,9]`, "[-3:]", `[7,8,9]`},
		{`[0,1,2]`, "[5:10]", `[]`},
		{`[0,1,2]`, "[::9007199254740993]", `[0]`},
		{people, "people[*].first", `["James","Jacob","Jay"]`},
		{people, "people[:2].first", `["James","Jacob"]`},
		{people, "people[*].first | [0]", `"James"`},
		{people, "people[*].tags[0]", `["a","c"]`},
		{people, "people[].tags[]", `["a","b","c"]`},
		{people, "people[*].tags[*]", `[["a","b"],["c"]]`},
		{people, "people[?age > `20`].[first, age]", `[["James",30],["Jay",25]]`},
		{people, "people[?age > `20` && first != 'Jay'].first", `["James"]`},
		{people, "people[?age == `20` || age == `30`].first | length(@)", `2`},
		{people, "people[?!age].missing", `["different"]`},
		{people, "people[?tags[?@ == 'c']].first", `["Jacob"]`},
		{people, "people[?(age > `20`) && !(first == 'Jay')].first", `["James"]`},
		{people, "people[?contains(tags || `[]`, 'a')].{name: first, \"how old\": age}", `[{"how old":30,"name":"James"}]`},
		{people, "foo.[bar, nope]", `["baz",null]`},
		{people, "foo.{x: bar}", `{"x":"baz"}`},
		{people, "nope.{x: bar}", `null`},
		{people, "foo.*", `["baz"]`},
		{`{"ops": {"a": {"n": 2}, "b": {"n": 3}, "c": "x"}}`, "ops.*.n", `[2,3]`},
		{`{"ops": {"a": {"n": 2}, "b": {"n": 3}}}`, "*.*.n", `[[2,3]]`},
		{`[[0, 1], 2, [3], 4, [5, [6, 7]]]`, "[]", `[0,1,2,3,4,5,[6,7]]`},
		{`[[0, 1], 2, [3], 4, [5, [6, 7]]]`, "[][]", `[0,1,2,3,4,5,6,7]`},
		{`{"a": [{"b": [1, 2]}, {"b": [3]}]}`, "a[*].b[]", `[1,2,3]`},
		{`{"a": [{"b": [1, 2]}, {"b": [3]}]}`, "(a[*].b)[0]", `[1,2]`},
		{`{"a": "", "b": [], "c": {}, "d": 0, "e": false}`, "[a || 'x', b || 'x', c || 'x', d || 'x', e || 'x']", `["x","x","x",0,"x"]`},
		{`{"a": 1, "b": 2}`, "a && b", `2`},
		{`{"a": 1, "b": 2}`, "a < b || nope", `true`},
		{`{"a": {"x": [1, {"y": 2}]}, "b": {"x": [1, {"y": 2}]}}`, "[a == b, a != b, a.x == `[1]`]", `[true,false,false]`},
		{`{"d": "2026-02-01"}`, "[d > '2026-01-01', d > `1`]", `[true,null]`},
		{`{}`, "`{\"a\": [1, \"\\`\"]}`", "{\"a\":[1,\"`\"]}"},
		{`{}`, "`plain`", `"plain"`},
		{`{}`, `'it\'s \n'`, `"it's \\n"`},
		{`5`, "@", `5`},
		// The functions.
		{`{}`, "[abs(`-1`), ceil(`1.2`), floor(`1.8`), avg(`[10, 15, 20]`), sum(`[1, 2.5]`), sum(`[]`), avg(`[]`)]", `[1,2,1,15,3.5,0,null]`},
		{`{}`, "[contains('foobar', 'foo'), contains(`[\"a\", [1]]`, `[1]`), contains('x', `1`), starts_with('abc', 'a'), ends_with('abc', 'a')]", `[true,true,false,true,false]`},
		{`{}`, "[join(', ', `[\"a\", \"b\"]`), length('añb'), length(`{\"a\": 1}`), length(`[1, 2]`)]", `["a, b",3,1,2]`},
		{`{"b": 1, "a": 2}`, "[keys(@), values(@)]", `[["a","b"],[2,1]]`},
		{`{"l": [3, 1, 2], "t": ["b", "a"]}`, "[sort(l), sort(t), max(l), min(t), max(`[]`)]", `[[1,2,3],["a","b"],3,"a",null]`},
		{people, "sort_by(people[?age], &age)[*].first", `["Jacob","Jay","James"]`},
		{people, "[max_by(people[?age], &age).first, min_by(people[?age], &first).first]", `["James","Jacob"]`},
		{people, "map(&first, people)", `["James","Jacob","Jay",null]`},
		{`{}`, "[to_string(`[1, \"a\"]`), to_string('a'), to_number('1.5'), to_number('x'), to_number(`true`)]", `["[1,\"a\"]","a",1.5,null,null]`},
		{`{"l": [1, "a", null, true, [], {}]}`, "map(&type(@), l)", `["number","string","null","boolean","array","object"]`},
		{`{"b": null, "c": 2}`, "[not_null(a, b, c), to_array('x'), to_array(`[1]`), reverse('añ'), reverse(`[1, 2]`)]", `[2,["x"],[1],"ña",[2,1]]`},
		{`{}`, "merge(`{\"a\": 1, \"b\": 2}`, `{\"b\": 3}`)", `{"a":1,"b":3}`},
	} {
		var data any
		if err := json.Unmarshal([]byte(c.data), &data); err != nil {
			t.Fatalf("%s: %v", c.data, err)
		}
		got, err := expression.JMESPath(data, c.query, nil)
		if err != nil {
			t.Errorf("%s: %v, want %s", c.query, err, c.want)
			continue
		}
		written, _ := json.Marshal(got)
		if string(written) != c.want {
			t.Errorf("%s = %s, want %s", c.query, written, c.want)
		}
	}
}

func TestJMESPathSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	for query, want := range map[string]string{
		"":                             "needs a query",
		"a[":                           "nothing more at position 2",
		"a.":                           "nothing more",
		"a b":                          `an unexpected "b"`,
		"a.[":                          "nothing more",
		"a.`1`":                        "an unexpected",
		"a[?b":                         "nothing more",
		"[*":                           "nothing more",
		"foo[a]":                       `an unexpected "a"`,
		"{a}":                          `an unexpected "}"`,
		"a = b":                        `the character "="`,
		"a # é":                        `the character "#"`,
		"'a":                           "not closed",
		"`a\"b`":                       "no JSON",
		"nope(a)":                      "no function nope()",
		"length()":                     "takes at least 1",
		"length(a, b)":                 "takes at most 1",
		"length(`1`)":                  "needs string or array or object as argument 1, not number",
		"sort(`[1, \"a\"]`)":           "numbers alone or strings alone",
		"sort_by(`[1]`, a)":            "needs expression as argument 2",
		"join(',', `[1]`)":             "needs a list of strings",
		"sum(`[\"a\"]`)":               "needs a list of numbers",
		"[::0]":                        "the step 0",
		"[1:2:3:4]":                    "an unexpected",
		"[99999999999999999999]":       "an unreadable number",
		"&a":                           "is for a function",
		strings.Repeat("(", 500):       "nested more than",
		strings.Repeat("!", 500) + "a": "nested more than",
	} {
		if got, err := expression.JMESPath([]any{1.0, 2.0}, query, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40s = %v (%v), want an error that says %q", query, got, err, want)
		}
	}
}

func TestJMESPathInAnExpression(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	ctx := expression.Context{
		JSON:  map[string]any{"rows": []any{map[string]any{"n": 1.0, "at": at}, map[string]any{"n": 2.0}}},
		Input: map[string][]map[string]any{"main": {{"name": "Ada"}, {"name": "Bob"}}},
	}
	answers(t, ctx, map[string]string{
		"$jmespath($json, 'rows[?n > `1`].n | [0]')":                    `2`,
		"$jmespath($json, 'rows[*].at')":                                `["2026-02-01T00:00:00Z"]`,
		"$jmespath($json, \"rows[?at > '2026'].n\")":                    `[1]`,
		"$jmespath($input.all(), '[*].json.name')":                      `["Ada","Bob"]`,
		"$jmesPath({ a: { b: 2 } }, 'a.b')":                             `2`,
		"$jmespath($json, 'nope') ?? 'none'":                            `"none"`,
		"$json.rows.map(r => $jmespath(r, 'n'))":                        `[1,2]`,
		"['n', 'at', 'n'].map(q => $jmespath($json.rows[0], q)).length": `3`,
	})
	refuses(t, ctx, map[string]string{
		"$jmespath($json)":    "takes at least 2",
		"$jmespath($json, 1)": "a query as text",
	})
	if got, _ := json.Marshal(ctx.JSON); string(got) != `{"rows":[{"at":"2026-02-01T00:00:00Z","n":1},{"n":2}]}` {
		t.Errorf("a query changed the item: %s", got)
	}
}

// A script's query is read and written as JSON, and has no more of the server than
// an expression. It ends with the script.
func TestAQueryOfAScript(t *testing.T) {
	t.Parallel()
	if got, err := expression.JMESPathJSON(`{"a":[1,{"b":"<é>"}]}`, "a[1]", nil); err != nil || got != `{"b":"<é>"}` {
		t.Errorf("the answer is %s (%v)", got, err)
	}
	over := make(chan struct{})
	close(over)
	if _, err := expression.JMESPathJSON(`{}`, "@", over); !errors.Is(err, expression.ErrStopped) {
		t.Errorf("error = %v, want %v", err, expression.ErrStopped)
	}
	// Six million empty objects are 18 MB of text and over 256 MB once read.
	large := "[" + strings.Repeat("{},", 6_000_000) + "{}]"
	if _, err := expression.JMESPathJSON(large, "length(@)", nil); err == nil || !strings.Contains(err.Error(), "the data takes more than") {
		t.Errorf("error = %v, want the data refused", err)
	}
	for data, want := range map[string]string{"{": "JSON", strings.Repeat("[", 20_000) + strings.Repeat("]", 20_000): "depth"} {
		if _, err := expression.JMESPathJSON(data, "@", nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.10s: error = %v, want %q", data, err, want)
		}
	}
}

// Whatever a query is, it is answered or refused, and soon. This is a fuzz test
// that runs every time: FuzzJMESPath looks further.
func TestNoJMESPathPanicsOrRunsOn(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "b", ".", "[", "]", "[]", "[*]", "[?", "*", "|", "||", "&&", "!", "==", "<", ">=", "(", ")", "{", "}", ",", ":", "@", "&", "&a", "`1`", "`[1,2]`", "'x'", "\"q\"", "0", "-1", "1:", "sort(", "sort_by(", "map(&", "length(", "join('',", "to_string(", "max_by(", "reverse(", "merge(", " ", "\\", "`", "é", "\x00"}
	for range 60_000 {
		var query strings.Builder
		for range 1 + random.IntN(14) {
			query.WriteString(pieces[random.IntN(len(pieces))])
		}
		tryQuery(t, query.String())
	}
}

func FuzzJMESPath(f *testing.F) {
	for _, seed := range []string{"a.b[0].c", "[?a > `1`].{x: a}", "sort_by(@, &a)[::-1]", "*.a[] | [0]", "map(&to_string(@), b) | join(',', @)"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, query string) { tryQuery(t, query) })
}

func tryQuery(t *testing.T, query string) {
	t.Helper()
	data := map[string]any{"a": []any{map[string]any{"a": 1.0, "b": "x"}, map[string]any{"a": 2.0}, []any{3.0, nil}, "t"}, "b": map[string]any{"a": []any{2.0, 1.0}, "q": nil}, "q": "text"}
	started := time.Now()
	value, err := expression.JMESPath(data, query, nil)
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("%q took %s", query, took)
	}
	if err != nil {
		return
	}
	if _, err := json.Marshal(value); err != nil {
		t.Fatalf("%q = %#v, which is no JSON: %v", query, value, err)
	}
}
