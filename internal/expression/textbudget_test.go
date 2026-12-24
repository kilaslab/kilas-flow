package expression_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func rowsContext(rows int, row func(int) any) expression.Context {
	list := make([]any, rows)
	for index := range list {
		list[index] = row(index)
	}
	return expression.Context{JSON: map[string]any{
		"rows": list, "text": strings.Repeat("x", 1<<20),
	}}
}

// What an expression makes is counted before it is made, whichever way it grows.
func TestAnExpressionStopsBeforeItFillsTheMemory(t *testing.T) {
	ctx := rowsContext(60, func(index int) any { return float64(index) })
	for _, source := range []string{
		"$json.rows.reduce((a, b) => a + a, 'x').length",
		"$json.rows.reduce((a, b) => `${a}${a}`, 'x').length",
		"$json.rows.reduce((a, b) => a.concat(a), 'x').length",
		"$json.rows.reduce((a, b) => a.concat(a), ['x']).length",
		"$json.rows.reduce((a, b) => [a, a].flat(), ['x']).length",
		"$json.rows.reduce((a, b) => [a, a].flatMap(c => c), ['x']).length",
		"$json.rows.reduce((a, b) => a.replaceAll('x', 'xx'), 'x').length",
		"$json.rows.reduce((a, b) => [a, a].join(''), 'x').length",
		"$json.rows.map(c => $json.text).join($json.text + $json.text).length",
		"$json.rows.map(c => $json.rows.map(d => $json.text)).length",
		"$json.rows.map(c => $json.rows.map(d => $json.text.toUpperCase())).length",
		"$json.rows.reduce((a, b) => JSON.stringify(a), '\"').length",
		"$json.rows.reduce(JSON.stringify).length",
		"$json.rows.reduce((a, b) => encodeURIComponent(a), '%').length * $json.rows.reduce((a, b) => a + a, '%').length",
		// One list held twice at every level, until something writes it out.
		"$json.rows.reduce((a, b) => [a, a], 'x')",
		"$json.rows.reduce((a, b) => ({ a: a, b: a }), 'x')",
		"JSON.stringify($json.rows.reduce((a, b) => [a, a], 'x')).length",
		"String($json.rows.reduce((a, b) => [a, a], 'x')).length",
		"$json.rows.reduce((a, b) => [a, a], 'x').toString().length",
		"$json.rows.reduce((a, b) => [a, a], 'x').toJsonString().length",
		"$json.rows.reduce((a, b) => [a, a], 'x') == 'x'",
		"$json.rows.reduce((a, b) => [a, a], 'x') < 'x'",
		"$json.rows.reduce((a, b) => [a, a], 'x') * 2",
		"[$json.rows.reduce((a, b) => [a, a], 'x'), 1].sort().length",
		"$json.text.includes($json.rows.reduce((a, b) => [a, a], 'x'))",
		"$json.text.replace('x', $json.rows.reduce((a, b) => [a, a], 'x')).length",
	} {
		t.Run(source, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			started := time.Now()
			_, err := expression.Evaluate("{{ "+source+" }}", ctx)
			runtime.ReadMemStats(&after)
			if err == nil || !strings.Contains(err.Error(), "expression stopped") {
				t.Errorf("answered with error %v, want it stopped", err)
			}
			if made := (after.TotalAlloc - before.TotalAlloc) >> 20; made > 2500 || time.Since(started) > 20*time.Second {
				t.Errorf("it made %d MiB in %s first", made, time.Since(started))
			}
		})
	}
}

// A value nested once for every entry would take the stack of the process.
func TestAnExpressionStopsAtAValueNestedTooDeep(t *testing.T) {
	t.Parallel()
	ctx := rowsContext(200_000, func(int) any { return 1.0 })
	for _, source := range []string{
		"$json.rows.reduce((a, b) => [a], 'x')",
		"JSON.stringify($json.rows.reduce((a, b) => ({ a: a }), 'x'))",
		"'' + $json.rows.reduce((a, b) => [a], 'x')",
	} {
		if _, err := expression.Evaluate("{{ "+source+" }}", ctx); err == nil || !strings.Contains(err.Error(), "nested too deep") {
			t.Errorf("%s: error %v, want it stopped", source, err)
		}
	}
}

// Large and ordinary: none of these is near a limit.
func TestALargeReportIsStillWritten(t *testing.T) {
	t.Parallel()
	ctx := rowsContext(4_000, func(index int) any {
		return map[string]any{"name": fmt.Sprintf("Customer %d", index), "note": strings.Repeat("n", 100), "tags": []any{"a", "b"}}
	})
	for _, source := range []string{
		"$json.rows.reduce((text, row) => text + row.name + ': ' + row.note + '\\n', '').length",
		"$json.rows.reduce((text, row) => `${text}${row.name}: ${row.note}\\n`, '').length",
		"$json.rows.map(row => `${row.name}: ${row.note}`).join('\\n').length",
		"JSON.stringify($json.rows, null, 2).length",
		"$json.rows.map(row => ({ name: row.name.toUpperCase(), note: row.note })).length",
		"$json.rows.flatMap(row => row.tags).length",
		"$json.rows.filter(row => JSON.stringify(row).includes('9')).length",
		"$json.rows",
	} {
		if _, err := expression.Evaluate("{{ "+source+" }}", ctx); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}

// Array.from took its function and said nothing of leaving it out.
func TestArrayFromTakesAFunction(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"Array.from([1, 2], x => x * 2).join()":    "2,4",
		"Array.from('añ', (c, i) => c + i).join()": "a0,ñ1",
		"Array.from([1, 2]).join()":                "1,2",
		"Array.from('').length + ''":               "0",
	} {
		if got, err := expression.Evaluate("{{ "+source+" }}", expression.Context{}); err != nil || got != want {
			t.Errorf("%s = %v (%v), want %q", source, got, err, want)
		}
	}
}
