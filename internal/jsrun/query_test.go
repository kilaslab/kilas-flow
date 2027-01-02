package jsrun_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// $jmespath in code answers as it does in an expression.
func TestJMESPathInCodeIsThatOfAnExpression(t *testing.T) {
	data := `{"people":[{"first":"Añ","age":30,"tags":["x","y"]},{"first":"Jay","age":25,"tags":[]},{"age":null}],
		"n":1.5,"text":"a\"b\u2028</x>","map":{"b":{"v":2},"a":{"v":1}},"none":null}`
	queries := []string{
		"people[?age > `26`].first", "people[*].{name: first, tags: tags}", "people[].tags[]", "map.*.v", "keys(map)", "people[-1]",
		"sort_by(people[?age], &age)[*].first", "length(people) > `2` && text", "none", "nope.a", "n", "@", "sum(people[?age].age)", "to_string(people[0])",
		// Refused, in the same words.
		"people[", "nope(people)", "sum(people)", "", "&a", strings.Repeat("a", 20_000),
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(data), &object); err != nil {
		t.Fatal(err)
	}
	asked, _ := json.Marshal(queries)
	result := mustRun(t, newRunner(), jsrun.Task{
		Items: []workflow.Item{{JSON: object}},
		Source: "const ask = (query) => { try { return { answer: $jmespath($json, query) } } catch (error) { return { refused: error.message } } }\n" +
			"return [{ json: { got: " + string(asked) + ".map(ask) } }]",
	})
	for index, got := range result.Items[0].JSON["got"].([]any) {
		want := map[string]any{}
		if answer, err := expression.JMESPath(object, queries[index], nil); err != nil {
			want["refused"] = err.Error()
		} else {
			want["answer"] = answer
		}
		wanted, _ := json.Marshal(want)
		if written, _ := json.Marshal(got); string(written) != string(wanted) {
			t.Errorf("%.60s = %s, want %s", queries[index], written, wanted)
		}
	}
}

func TestJMESPathTakesWhateverCodeHolds(t *testing.T) {
	result := mustRun(t, newRunner(), jsrun.Task{Items: numbered(2), Source: strings.Join([]string{
		"const made = { at: new Date(0), skip: undefined, call() {}, nan: NaN, list: [undefined, 1] }",
		"const answer = $jmespath(made, '@')",
		"answer.list.push(2)",
		"const refused = [[], [made], [made, 1], ['@', 'a', 'b']].map((args) => { try { $jmespath(...args); return '' } catch (error) { return error.message } })",
		"const self = {}; self.self = self",
		"let circle = ''; try { $jmespath(self, '@') } catch (error) { circle = error.name }",
		"JSON.parse = JSON.stringify = null",
		"return [{ json: { answer, kept: made.list.length, refused, circle, nothing: $jmespath(undefined, 'a'), other: $jmesPath(items, '[*].json.n') } }]",
	}, "\n")})
	got, _ := json.Marshal(result.Items[0].JSON)
	call := "needs the data and then a query as text: $jmespath($json, 'rows[*].name')"
	for _, want := range []string{
		`"answer":{"at":"1970-01-01T00:00:00.000Z","list":[null,1,2],"nan":null}`, `"kept":2`, `"circle":"TypeError"`, `"nothing":null`, `"other":[0,1]`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the code got %s, want %s", got, want)
		}
	}
	for index, refused := range result.Items[0].JSON["refused"].([]any) {
		if !strings.Contains(refused.(string), call) {
			t.Errorf("call %d was refused with %q, want %q", index, refused, call)
		}
	}
}

// doubling is a query whose answer is its data so many times doubled.
func doubling(times int) string {
	return strings.TrimSuffix(strings.Repeat("[@, @][] | ", times), " | ")
}

// A query has the limits of an expression, and the code can catch it. What the
// code may be handed and hand over is bounded as well.
func TestJMESPathIsBounded(t *testing.T) {
	result := mustRun(t, newRunner(), jsrun.Task{Source: strings.Join([]string{
		"const ask = (data, query) => { try { $jmespath(data, query); return 'answered' } catch (error) { return error.message } }",
		"const part = 'x'.repeat(2 ** 24)",
		"return [{ json: { got: [ask([1], '" + doubling(60) + "'), ask([part, part, part], '[0]'), ask(part + part.slice(9) + 'é'.repeat(9), '@'), ask([part], '[@, @, @]')] } }]",
	}, "\n")})
	for index, want := range []string{"expression stopped", "the data is more than 32 MiB", "the data is more than 32 MiB", "the answer is more than 32 MiB"} {
		if got := result.Items[0].JSON["got"].([]any)[index].(string); !strings.Contains(got, want) {
			t.Errorf("query %d: %q, want %q", index, got, want)
		}
	}
}

// The time of the step runs on in a query, and a cancelled run ends it.
func TestAQueryEndsWithItsStep(t *testing.T) {
	source := "const data = Array.from({ length: 20000 }, (_, n) => ({ n }))\n" +
		"for (;;) { try { $jmespath(data, '" + strings.Repeat("[*] | ", 200) + "length(@)') } catch (error) {} }"
	began := time.Now()
	_, err := runTask(t, jsrun.Task{Source: source, Limits: jsrun.Limits{Timeout: 300 * time.Millisecond}})
	if !errors.Is(err, jsrun.ErrTimeLimit) || time.Since(began) > 10*time.Second {
		t.Fatalf("Run() error = %v after %v, want the time limit", err, time.Since(began))
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	began = time.Now()
	if _, err = newRunner().Run(ctx, jsrun.Task{Source: source}); !errors.Is(err, context.Canceled) || time.Since(began) > 8*time.Second {
		t.Fatalf("Run() error = %v after %v, want the cancellation", err, time.Since(began))
	}
}

// $prevNode is that of the first item in all-items code, and of each item in
// per-item code.
func TestPrevNodeIsThatOfTheItem(t *testing.T) {
	asked := 0
	roots := jsrun.Roots{Previous: func(index int) *jsrun.PreviousNode {
		asked++
		if index == 2 {
			return nil
		}
		return &jsrun.PreviousNode{Name: fmt.Sprint("Up ", index), OutputIndex: index, RunIndex: 3}
	}}
	all := mustRun(t, newRunner(), jsrun.Task{Items: numbered(3), Roots: roots,
		Source: "return [{ json: { ...$prevNode, same: items.every(() => $prevNode.name === 'Up 0') } }]"})
	if got := fmt.Sprint(all.Items[0].JSON); got != "map[name:Up 0 outputIndex:0 runIndex:3 same:true]" || asked != 1 {
		t.Errorf("$prevNode = %s, asked for %d times, want that of the first item, asked for once", got, asked)
	}
	each := mustRun(t, newRunner(), jsrun.Task{Items: numbered(3), Roots: roots, Mode: jsrun.ModeEachItem,
		Source: "return { json: { name: $prevNode.name ?? 'none', output: $prevNode.outputIndex, run: $prevNode.runIndex } }"})
	if got := fmt.Sprint(each.Items[0].JSON, each.Items[1].JSON, each.Items[2].JSON); got != "map[name:Up 0 output:0 run:3] map[name:Up 1 output:1 run:3] map[name:none]" {
		t.Errorf("$prevNode = %s, want that of each item", got)
	}
}
