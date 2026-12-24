package expression_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func rowsContext(count int) expression.Context {
	rows := make([]any, count)
	for index := range rows {
		rows[index] = map[string]any{"name": fmt.Sprintf("Customer %d", index), "note": strings.Repeat("n", 100), "tags": []any{"a", "b"}}
	}
	return expression.Context{JSON: map[string]any{"rows": rows, "text": strings.Repeat("x", 1<<20)}}
}

// An expression that would take all memory or all of the stack ends with an
// error, and whatever else the process does goes on.
func TestAnExpressionStopsAtItsLimits(t *testing.T) {
	ctx := rowsContext(60)
	deep := strings.Repeat("(", 900)
	big := strings.TrimSuffix(strings.Repeat("$json,", 1_000), ",")
	doubled := func(text string, size int) string {
		return fmt.Sprintf("$json.rows.reduce((a, b) => a.length < %d ? a + a : a, '%s')", size, text)
	}
	stop := map[string]string{
		"[f => [f][0](f)].map(f => [f][0](f)).length":                                             "call each other too deep",
		"[f => [f][0](f) + 1].map(f => [f][0](f)).length":                                         "call each other too deep",
		"[f => " + deep + "[f][0](f)" + strings.Repeat(")", 900) + "].map(f => [f][0](f)).length": "call each other too deep",
		"[f => [f][0](f)" + strings.Repeat(" + 1", 20_000) + "].map(f => [f][0](f)).length":       "call each other too deep",
		"[(f, g) => [g][0](g, f)].map(f => [f][0](f, (g, h) => [h][0](h, g))).length":             "call each other too deep",
		"[f => [1].map(x => [f][0](f))].map(f => [f][0](f)).length":                               "call each other too deep",
		"$json.rows.reduce((a, b) => a + a, 'x').length":                                          "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => `${a}${a}`, 'x').length":                                     "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => a.concat(a), 'x').length":                                    "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => a.replaceAll('x', 'xx'), 'x').length":                        "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => [a, a].join(''), 'x').length":                                "more than 128 MiB of text",
		"$json.text.replaceAll('x', [$json.text]).length":                                         "more than 128 MiB of text",
		"$json.rows.map(r => 1).concat($json.rows).concat($json.rows).join([$json.text]).length":  "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => a.concat(a), ['x']).length":                                  "list of more than",
		"$json.rows.reduce((a, b) => [a, a].flat(), ['x']).length":                                "list of more than",
		"$json.rows.reduce((a, b) => [a, a].flatMap(c => c), ['x']).length":                       "list of more than",
		"$json.rows.reduce((a, b) => [].concat(...a, ...a), ['x']).length":                        "list of more than",
		"$json.rows.reduce((a, b) => [a, a], 'x')":                                                "its result is larger",
		"$json.rows.reduce((a, b) => ({ a: a, b: a }), 'x')":                                      "its result is larger",
		"JSON.stringify($json.rows.reduce((a, b) => [a, a], 'x')).length":                         "more than 128 MiB of text",
		"JSON.stringify($json.rows.reduce((a, b) => ({ a: a, b: a }), 'x'), null, 2).length":      "more than 128 MiB of text",
		"String($json.rows.reduce((a, b) => [a, a], 'x')).length":                                 "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => [a, a], 'x').toString().length":                              "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => [a, a], 'x').toDateTime()":                                   "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => [a, a], 'x') == 'x'":                                         "more than 128 MiB of text",
		"$json.text.includes($json.rows.reduce((a, b) => [a, a], 'x'))":                           "more than 128 MiB of text",
		"[$json.rows.reduce((a, b) => [a, a], 'x'), [1]].sort().length":                           "more than 128 MiB of text",
		"$json.rows.map(r => $json.rows.map(s => $json.text + s.name)).length":                    "its result is larger",
		"[" + big + "]": "its result is larger",
		"JSON.stringify($json.rows.flatMap(r => $json.rows).reduce((a, b) => [a], $json.rows), null, 10).length": "more than 128 MiB of text",
		"JSON.stringify([" + doubled("<", 30_000_000) + "]).length":                                              "more than 128 MiB of text",
		doubled("x", 10_000_000) + ".split('').length":                                                           "list of more than",
		"Array.from(" + doubled("x", 10_000_000) + ").length":                                                    "list of more than",
		"JSON.parse('[' + " + doubled("1,", 12_000_000) + " + '0]').length":                                      "list of more than",
		"'x'.match(" + doubled("a?", 200_000) + ")":                                                              "a pattern of more than",
		"$now.toFormat(" + doubled("d ", 200_000) + ").length":                                                   "a pattern of more than",
		"encodeURIComponent(" + doubled(" ", 60_000_000) + ").length":                                            "more than 128 MiB of text",
		"$json.rows.reduce((a, b) => [a, a], ({ a: 1 }))":                                                        "its result is larger",
		"$json.rows.flatMap(r => $json.rows).reduce((a, b) => [a], 1)":                                           "",
		"$json.rows.map(r => $json.rows.flatMap(s => $json.rows)).flat().reduce((a, b) => [a], 1)":               "nested too deep",
		"'' + $json.rows.map(r => $json.rows.flatMap(s => $json.rows)).flat().reduce((a, b) => ({ a: a }), 1)":   "nested too deep",
	}
	var group sync.WaitGroup
	for source, reason := range stop {
		_, err := expression.Evaluate("{{ "+source+" }}", ctx)
		if reason == "" && err != nil || reason != "" && (err == nil || !strings.Contains(err.Error(), reason)) {
			t.Errorf("%.120s: error %v, want %q", source, err, reason)
		}
	}
	// A template with slots has the same limits.
	double := "{{ $json.rows.reduce((a, b) => a + a, 'x').length }}"
	if _, err := expression.FillSlots("a "+double, true, nil, ctx); err == nil {
		t.Error("a template with slots is not stopped")
	}
	if _, err := expression.FillSlots(strings.Repeat("{context}", 200), true, map[string]string{"{context}": strings.Repeat("x", 1<<20)}, ctx); err == nil {
		t.Error("a slot that is repeated is not stopped")
	}
	// Many at once, beside ordinary ones.
	for range 16 {
		group.Go(func() {
			if _, err := expression.Evaluate("{{ [f => [f][0](f)].map(f => [f][0](f)).length }}", ctx); err == nil {
				t.Error("not stopped beside others")
			}
		})
		group.Go(func() {
			if got, err := expression.Evaluate("{{ $json.rows.map(r => r.name).length }}", ctx); err != nil || got != 60.0 {
				t.Errorf("an ordinary expression beside them = %v, %v", got, err)
			}
		})
	}
	group.Wait()
}

// Large and ordinary expressions, and the deepest one that parses.
func TestOrdinaryExpressionsAreFarFromTheLimits(t *testing.T) {
	t.Parallel()
	ctx := rowsContext(3_000)
	nested := "$json.text.length"
	for range 60 {
		nested = "[1].map(x => " + nested + ")[0]"
	}
	for _, source := range []string{
		"$json.rows.reduce((text, row) => text + row.name + ': ' + row.note + '\\n', '').length",
		"$json.rows.reduce((sum, row) => ({ text: sum.text + row.name, count: sum.count + 1 }), { text: '', count: 0 }).count",
		"$json.rows.map(row => `${row.name}: ${row.note}`).join('\\n').length",
		"JSON.stringify($json.rows, null, 2).length",
		"$json.rows.flatMap(row => row.tags).length",
		"$json.rows.filter(row => row.name != null)",
		"$json.rows",
		strings.Repeat("(", 990) + "1" + strings.Repeat(")", 990),
		nested,
	} {
		if _, err := expression.Evaluate("{{ "+source+" }}", ctx); err != nil {
			t.Errorf("%.80s: %v", source, err)
		}
	}
}
