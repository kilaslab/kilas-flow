package expression_test

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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

// itemsContext has count items with a field of size bytes, as the node's input
// and as the output of the node X.
func itemsContext(count, size int) expression.Context {
	ctx := rowsContext(count, func(index int) any { return float64(index) })
	items := make([]map[string]any, count)
	for index := range items {
		items[index] = map[string]any{"id": float64(index), "data": strings.Repeat("d", size)}
	}
	ctx.Input = map[string][]map[string]any{"main": items}
	ctx.NodeItems = map[string]expression.NodeItem{"X": {JSON: items[0], Items: items}}
	return ctx
}

func number(index int) any { return float64(index) }

func namedGroups(count int) string {
	var pattern strings.Builder
	for index := range count {
		fmt.Fprintf(&pattern, "(?<g%d>)", index)
	}
	return pattern.String()
}

func customer(index int) any {
	return map[string]any{
		"id": float64(index), "name": fmt.Sprintf("Customer %d", index), "url": fmt.Sprintf("https://shop.example/%d", index),
		"note": strings.Repeat("n", 100), "city": "Bandung", "tags": []any{"a", "b"},
	}
}

// inside is body as the innermost of many maps.
func inside(levels int, body string) string {
	return strings.Repeat("[1].map(a => ", levels) + body + strings.Repeat(")", levels)
}

// Whatever way an expression grows, it stops with an error before it takes the
// memory or the processor from everybody else. The bounds are far above what it
// takes, so that a busy machine doesn't fail the test.
func TestAnExpressionStopsAtItsLimits(t *testing.T) {
	const (
		stopped = "expression stopped"
		steps   = "evaluation steps"
		memory  = "took more than 128 MiB"
		// One list held twice, sixty times over: small until it is written.
		doubled = "$json.rows.slice(0, 60).reduce((a, b) => [a, a], 'x')"
	)
	small := rowsContext(60, number)
	many := rowsContext(10_000, number)
	lists := rowsContext(10_000, func(int) any { return make([]any, 10_000) })
	items := itemsContext(10_000, 100)
	large := func(text string) expression.Context {
		return expression.Context{JSON: map[string]any{"text": strings.Repeat(text, 112<<20/len(text))}}
	}
	// A text of 1 MB and the cuts that take just over half of what is left, down
	// to a few hundred bytes.
	halves, cuts := "'"+strings.Repeat("x", 520)+"'", ""
	for size, mark := 520, 'K'; mark >= 'A'; size, mark = 2*size, mark-1 {
		halves += fmt.Sprintf(" + '%c' + 'x'.repeat(%d)", mark, size-20)
		cuts = fmt.Sprintf("%s.split('%c', 1)[0]", cuts, 'A'+'K'-mark)
	}
	apart := ""
	for letter := rune(0x100); letter < 0x1100; letter += 2 {
		apart += string(letter)
	}
	cases := []struct {
		name string
		ctx  expression.Context
		body string
		want string
	}{
		// A text that grows with every entry.
		{"+", small, "$json.rows.reduce((a, b) => a + a, 'x').length", stopped},
		{"a template", small, "$json.rows.reduce((a, b) => `${a}${a}`, 'x').length", stopped},
		{"concat", small, "$json.rows.reduce((a, b) => a.concat(a), 'x').length", stopped},
		{"replaceAll", small, "$json.rows.reduce((a, b) => a.replaceAll('x', 'xx'), 'x').length", stopped},
		{"join", small, "$json.rows.reduce((a, b) => [a, a].join(''), 'x').length", stopped},
		{"JSON in JSON", small, "$json.rows.reduce((a, b) => JSON.stringify(a), '\"').length", stopped},
		{"JSON in JSON by name", small, "$json.rows.reduce(JSON.stringify).length", stopped},
		{"a separator", small, "$json.rows.map(c => $json.text).join($json.text + $json.text).length", stopped},
		{"a separator in a list", many, "$json.rows.join([$json.text]).length", stopped},
		// A pattern whose groups and parts take the memory, not its text.
		{"a pattern of many groups", small, "/" + strings.Repeat("()", 990) + strings.Repeat("(?:x?){950}", 30) + "q/.test('x')", memory},
		{"a pattern of many groups in replace", small, "'xy'.replace(/y" + strings.Repeat("()", 990) + strings.Repeat("(?:x?){950}", 30) + "q/g, '')", memory},
		{"a replacement in a list", small, "$json.text.replaceAll('x', [$json.text]).length", stopped},
		// Lists that grow, or are kept.
		{"pieces of long texts", many, "[" + halves + "].map(t => $json.rows.map(r => (t + r)" + cuts + ")).length", steps},
		{"concat of lists", small, "$json.rows.reduce((a, b) => a.concat(a), ['x']).length", stopped},
		{"flat", small, "$json.rows.reduce((a, b) => [a, a].flat(), ['x']).length", stopped},
		{"flatMap", small, "$json.rows.reduce((a, b) => [a, a].flatMap(c => c), ['x']).length", stopped},
		{"spread", lists, "$json.rows.map(r => [].concat(...$json.rows)).length", stopped},
		{"kept texts", many, "$json.rows.map(c => $json.text + c).length", stopped},
		{"kept texts inside", small, "$json.rows.map(c => $json.rows.map(d => $json.text.toUpperCase())).length", stopped},
		{"kept JSON", many, "$json.rows.map(r => JSON.parse('[' + '1,'.repeat(100000) + '1]')).length", stopped},
		{"kept objects", many, "$json.rows.map(r => $json.rows.map(s => ({ a: 1 }))).length", stopped},
		{"kept by a function", many, "$json.rows.map(r => [1].reduce((t, x) => (u => t), $json.text + r)).length", stopped},
		{"characters", large("x"), "$json.text.split('').length", stopped},
		{"parts", large(","), "$json.text.split(',').length", stopped},
		// Written out larger than it is held.
		{"characters JSON escapes", large("\x01"), "JSON.stringify($json.text).length", memory},
		{"characters a URL escapes", large("%"), "encodeURIComponent($json.text).length", memory},
		{"the input for every entry", items, "JSON.stringify($json.rows.map(r => $input)).length", memory},
		{"a node for every entry", items, "JSON.stringify($json.rows.map(r => $('X'))).length", memory},
		{"doubled, handed back", small, doubled, "its result is larger"},
		{"doubled object, handed back", small, "$json.rows.reduce((a, b) => ({ a: a, b: a }), 'x')", "its result is larger"},
		{"doubled in JSON", small, "JSON.stringify(" + doubled + ").length", memory},
		{"doubled in String", small, "String(" + doubled + ").length", memory},
		{"doubled in toString", small, doubled + ".toString().length", memory},
		{"doubled in toJsonString", small, doubled + ".toJsonString().length", memory},
		{"doubled beside ==", small, doubled + " == 'x'", memory},
		{"doubled in a sort", small, "[" + doubled + ", 1].sort().length", memory},
		{"doubled as an argument", small, "$json.text.includes(" + doubled + ")", memory},
		{"doubled as a replacement", small, "$json.text.replace('x', " + doubled + ").length", memory},
		{"doubled as a unit", small, "$now.startOf(" + doubled + ")", memory},
		{"doubled as a zone", small, "$now.setZone(" + doubled + ")", memory},
		{"doubled as a key", small, "Object.fromEntries([[" + doubled + ", 1]])", memory},
		{"doubled as a date", small, doubled + ".toDateTime()", "a list is not a date"},
		{"doubled in a text", small, "1 }} and {{ " + doubled, memory},
		{"many texts in one", small, strings.Repeat("'x'.repeat(16000000) }}{{ ", 9) + "1", memory},
		// Functions that call themselves, and values nested as deep.
		{"a function that calls itself", small, "[f => [f][0](f)].map(f => [f][0](f)).length", "call each other too deep"},
		{"from deep inside", small, "[f => " + strings.Repeat("[", 900) + "[f][0](f)" + strings.Repeat("]", 900) + "].map(f => [f][0](f)).length", "call each other too deep"},
		{"a deep value back", rowsContext(200_000, number), "$json.rows.reduce((a, b) => [a], 'x')", "nested too deep"},
		{"a deep value in JSON", rowsContext(200_000, number), "JSON.stringify($json.rows.reduce((a, b) => ({ a: a }), 'x'))", "nested too deep"},
		{"a deep value in a text", rowsContext(200_000, number), "'' + $json.rows.reduce((a, b) => [a], 'x')", "nested too deep"},
		// Few steps of the language, and much work in each.
		{"matching", many, "$json.text.match('(x?){1000}y'.repeat(3))", steps},
		{"matching with groups", many, "$json.text.match('(x?)'.repeat(1000) + 'y')", steps},
		{"a pattern of wide classes", many, "'x'.match('(?i)' + '[B-\U0001E900]'.repeat(8100))", steps},
		{"a pattern of wide classes for each entry", many, "$json.rows.map(r => 'x'.match('(?i)' + '[\\\\x41-\\\\x{1E900}]'.repeat(9) + r)).length", steps},
		{"a pattern of many groups in match", small, "'x'.match('()'.repeat(990) + '(?:x?){950}'.repeat(30) + 'q')", memory},
		{"a pattern that repeats a class of many ranges", small, "'x'.match('^(?:[" + apart + "]){1000}')", "repeats too much"},
		{"a pattern that repeats", many, "'x'.match('(x?){1000}'.repeat(200))", "repeats too much"},
		{"extracting", large("x"), "$json.text.extractEmail()", steps},
		{"writing JSON", many, "$json.rows.map(r => JSON.stringify($json.text).length).length", steps},
		{"reading JSON", large("1,"), "JSON.parse($json.text)", steps},
		{"escaping", many, "['%'.repeat(1000000)].map(t => $json.rows.map(r => encodeURIComponent(t).length)).length", steps},
		{"finding a character", rowsContext(100_000, number), "$json.rows.map(r => $json.text.charAt(1000000)).length", steps},
		{"a large result, passed on", rowsContext(500_000, number), inside(200, "$json.rows.map(r => ({ a: r }))") + ".length", steps},
		// Regular expressions: at every place every part of one can be in question.
		{"a pattern that looks far", rowsContext(1, number), "$json.text.replace(/x.*y|x/g, '').length", steps},
		{"a pattern in every row", many, "$json.rows.filter(r => /(x+x+)+y/.test($json.text)).length", steps},
		{"a pattern with groups", many, "$json.text.replace(/(x?)(x?)(x?)(x?)(x?)(x?)(x?)(x?)(x?){900}y/g, '$1').length", steps},
		{"a pattern for each row", many, "$json.rows.map(r => new RegExp('[а-я]{999}' + r, 'i').test('x')).length", steps},
		{"many groups in an empty text", many, "$json.rows.map(r => $json.rows.map(s => ''.search(/" + strings.Repeat("()", 900) + "a{900}/))).length", steps},
		{"a long pattern in every row", many, "$json.rows.map(r => $json.rows.map(s => /a{990}b{990}c{990}/.test('a'))).length", steps},
		{"many groups by name", many, "(m => $json.rows.map(r => $json.rows.map(s => m.groups.g1)).length)(''.match(/" + namedGroups(900) + "/))", steps},
		{"the texts of many matches", many, "$json.rows.map(r => ($json.text + r).match(/x/)).map(m => m.input.length).length", memory},
		{"many places to replace", large("x"), "$json.text.replace(/x/g, () => 'y').length", stopped},
		{"many places to cut", large("x"), "$json.text.split(/x/).length", stopped},
		{"many matches", large("x"), "[...$json.text.matchAll(/(x)/g)].length", stopped},
		{"a replacement that grows", small, "$json.text.replace(/x/g, '$`').length", stopped},
		{"a replacement of all before", small, "'x'.repeat(100000).replace(/x/g, \"$'\").length", memory},
		{"texts of a pattern", small, "$json.rows.reduce((a, b) => a.replace(/x/g, '$&$&'), 'x').length", stopped},
		// Lists and objects put into others.
		{"spread in a list", small, "$json.rows.reduce((a, b) => [...a, ...a], ['x']).length", stopped},
		{"spread for every row", lists, "$json.rows.map(r => [...$json.rows]).length", stopped},
		{"spread in an object", rowsContext(5_000, number), "Object.keys($json.rows.reduce((o, r) => ({ ...o, [r]: { ...o } }), {})).length", stopped},
		{"characters spread", large("x"), "[...$json.text].length", stopped},
		{"a set of characters", large("x"), "new Set($json.text).size", stopped},
		{"a long array", small, "Array(4000000000).fill(0).length", stopped},
		{"arrays of rows", many, "$json.rows.map(r => Array(100000).fill(r)).length", stopped},
		{"parts of one", rowsContext(1_000_000, number), "$json.rows.map(r => $json.rows.chunk(1)).length", stopped},
		{"assigned to", rowsContext(5_000, number), "$json.rows.map(r => Object.assign({}, $json.rows)).length", stopped},
		{"the rest of a list", many, "$json.rows.map(r => (([a, ...rest]) => rest)($json.rows)).length", stopped},
		// Functions with statements.
		{"a function with statements that calls itself", small, "(() => { const f = g => { const x = g(g); return x; }; return f(f); })()", "call each other too deep"},
		{"blocks in blocks that call themselves", small, "(() => { const f = g => " + strings.Repeat("{ if (1) ", 200) + "{ return g(g) }" + strings.Repeat("}", 200) + "; return f(f); })()", "call each other too deep"},
		{"many names for every row", many, "$json.rows.map(({ a" + strings.Repeat(", a", 900) + " }) => 1).length + $json.rows.map(r => $json.rows.map(({ a" + strings.Repeat(", a", 900) + " }) => 1)).length", steps},
		{"numbers with many digits", many, "$json.rows.map(r => $json.rows.map(s => 1e308.toLocaleString())).length", stopped},
		{"constants for every row", many, "$json.rows.map(r => { const t = $json.text + r; return t; }).length", stopped},
		{"a hash of every row", many, "$json.rows.map(r => $json.text.hash('sha512')).length", steps},
		{"a list for every date", many, "$json.rows.map(r => $json.rows.map(s => new Date(s).toLocaleString('en-US', { month: 'long' }))).length", steps},
		// The functions of n8n.
		{"a set of large lists", lists, "$json.rows.union($json.rows).length", stopped},
		{"every row against every other", many, "$json.rows.map(r => $json.rows.difference([r]).length).length", steps},
		{"a list that is appended to", small, "$json.rows.reduce((a, b) => a.append(...a), ['x']).length", stopped},
		{"merged for every row", rowsContext(5_000, number), "$json.rows.reduce((o, r) => o.merge({ [r]: { ...o } }), {}).keys().length", stopped},
		{"compacting a doubled list", small, doubled + ".compact().length", stopped},
		{"markdown in every row", many, "$json.rows.map(r => $json.text.removeMarkdown().length).length", steps},
		{"a deep value compacted", rowsContext(200_000, number), "$json.rows.reduce((a, b) => [a], 'x').compact()", "nested too deep"},
		{"a query over every row for every row", many, "$json.rows.map(r => $jmespath($json, 'rows[?@ > `5`] | length(@)')).length", steps},
		{"a query that doubles", small, "$jmespath('x', '" + strings.Repeat("[@, @] | ", 60) + "to_string(@)').length", memory},
		{"a query that sorts for every row", many, "$json.rows.map(r => $jmespath($json, 'sort_by(rows, &to_string(@))[0]')).length", stopped},
		{"a query deep in brackets", small, "$jmespath($json, '" + strings.Repeat("[", 1_000) + "a" + strings.Repeat("]", 1_000) + "')", "nested more than"},
		{"a long query", small, "$jmespath($json, $json.text)", "longer than"},
		{"a long date pattern", small, "$now.format('zy'.repeat(8000000))", "the pattern is longer than"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.want == steps {
				// These take a second each and next to no memory.
				t.Parallel()
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			started := time.Now()
			_, err := expression.Evaluate("{{ "+c.body+" }}", c.ctx)
			took := time.Since(started)
			runtime.ReadMemStats(&after)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("answered with error %.300v, want one that says %q", err, c.want)
			} else if len(err.Error()) > 1000 {
				t.Errorf("the error is %d bytes long", len(err.Error()))
			}
			// What was made in all, garbage too: a wide bound on what was held.
			if made := (after.TotalAlloc - before.TotalAlloc) >> 20; c.want != steps && made > 2500 {
				t.Errorf("it made %d MiB first", made)
			}
			if took > time.Minute {
				t.Errorf("it took %s", took)
			}
		})
	}
}

// Large and ordinary: a limit that stops one of these is wrong.
func TestLargeOrdinaryExpressionsAreNotStopped(t *testing.T) {
	const rows = 10_000
	customers := rowsContext(rows, customer)
	some := rowsContext(1_500, customer)
	deep := expression.Context{JSON: map[string]any{"json": strings.Repeat("[", 9_000) + strings.Repeat("]", 9_000)}}
	bodies := func(count, size int) expression.Context {
		ctx := itemsContext(count, size)
		ctx.JSON = nil
		return ctx
	}
	for _, c := range []struct {
		name string
		ctx  expression.Context
		body string
		want any
	}{
		{"a report of five columns", customers, "$json.rows.reduce((t, r) => t + r.id + ',' + r.name + ',' + r.url + ',' + r.city + ',' + r.note + '\\n', '').length", 1_536_670.0},
		{"a report in a template", customers, "$json.rows.reduce((t, r) => `${t}${r.name}: ${r.note}\\n`, '').length", 1_158_890.0},
		{"a report with its total", customers, "$json.rows.reduce((t, r) => ({ text: t.text + r.name + '\\n', total: t.total + r.id }), { text: '', total: 0 }).total", 49_995_000.0},
		{"a report by join", customers, "$json.rows.map(r => `${r.name}: ${r.note}`).join('\\n').length", 1_158_889.0},
		{"texts made and dropped", customers, "$json.rows.filter(r => r.note.repeat(200).toUpperCase().includes('NN')).length", rows * 1.0},
		{"texts looked at and dropped", customers, "$json.rows.map(r => r.note.repeat(200).toUpperCase().includes('NN') ? r : null).length", rows * 1.0},
		{"texts one after another", customers, "('abc' + ' '.repeat(97)).repeat(150000)" + strings.Repeat(".replaceAll('a', 'b').replaceAll('b', 'a')", 10) + ".length", 15_000_000.0},
		{"JSON of every row", customers, "$json.rows.filter(r => JSON.stringify(r).includes('9')).length", 3_439.0},
		{"JSON of all rows", customers, "JSON.parse(JSON.stringify($json.rows, null, 2)).length", rows * 1.0},
		{"new rows", customers, "$json.rows.map(r => ({ id: r.id, name: r.name.toUpperCase(), note: r.note, tags: r.tags })).length", rows * 1.0},
		{"tags of all rows", customers, "$json.rows.flatMap(r => r.tags).unique().length", 2.0},
		{"a list beside null", customers, "$json.rows.filter(r => $json.rows != null && $json.rows !== undefined).length", rows * 1.0},
		{"the first of each", some, "$json.rows.filter((r, i) => $json.rows.map(q => q.url).indexOf(r.url) === i).length", 1_500.0},
		{"is it in the list", some, "$json.rows.map(r => $json.rows.map(q => q.note).includes(r.note)).length", 1_500.0},
		{"each beside the next", customers, "$json.rows.map((r, i) => $json.rows.slice(i, i + 2).map(q => q.id).join() + $json.rows.at(i).id).length", rows * 1.0},
		{"the first that fits", customers, "$json.rows.map(r => $json.rows.find(q => q.id >= r.id % 10).name).length", rows * 1.0},
		{"is it in the text", some, "$json.rows.filter(r => !$json.text.includes(r.name)).length", 1_500.0},
		{"an object that grows", some, "Object.keys($json.rows.reduce((o, r) => Object.fromEntries(Object.entries(o).concat([[r.name, r.id]])), {})).length", 1_500.0},
		{"a pattern over all notes", customers, "$json.rows.map(r => r.note.replace(/[^a-z ]/gi, '').replace(/\\s+/g, ' ')).length", rows * 1.0},
		{"a pattern tested on each row", customers, "$json.rows.filter(r => /^https?:\\/\\/[\\w.-]+/.test(r.url)).length", rows * 1.0},
		{"a row for each match", customers, "[...$json.rows.map(r => r.name).join('\\n').matchAll(/^(\\w+)/gm)].map(m => m[1]).length", rows * 1.0},
		{"a date for each row", customers, "$json.rows.map(r => new Date(2024, 0, r.id).toLocaleDateString('en-US', { month: 'long', day: 'numeric' })).length", rows * 1.0},
		{"rows spread into new ones", customers, "$json.rows.map((r, i) => ({ ...r, i, [`k${i}`]: i })).length", rows * 1.0},
		{"a row at a time in statements", customers, "$json.rows.map(r => { const { name, id } = r; if (id % 2 === 0) { return name } return `${name}!` }).length", rows * 1.0},
		{"where a long text has a match", some, "$json.rows.map(r => (r.note.repeat(20) + r.id).match(/n\\d/).index).length", 1_500.0},
		{"each character with a function", expression.Context{JSON: map[string]any{"text": strings.Repeat("é", 500_000)}}, "$json.text.replaceAll('é', () => 'e').length", 500_000.0},
		{"names without doubles", customers, "[...new Set($json.rows.map(r => r.name))].length", rows * 1.0},
		{"few large items", bodies(30, 5<<20), "$input.all().map(i => i.json.data).filter(d => d.length > 1).length", 30.0},
		{"large items in a list", bodies(50_000, 3_000), "$input.all().filter(i => ['a', i.json.data].includes('a')).length", 50_000.0},
		{"many items handed back", bodies(50_000, 1_300), "$input.all().filter(i => i.json.id >= 0)", nil},
		{"many items of a node", bodies(5_000, 100), "$input.all().map(i => $items('X').length + $('X').all().length)[0]", 10_000.0},
		{"deep JSON", deep, "JSON.stringify(JSON.parse($json.json)).length", 18_000.0},
		{"deep JSON by toJsonString", deep, "JSON.parse($json.json).toJsonString().length", 18_000.0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := expression.Evaluate("{{ "+c.body+" }}", c.ctx)
			switch list, isList := got.([]any); {
			case err != nil:
				t.Error(err)
			case c.want == nil:
				if !isList || len(list) != 50_000 {
					t.Errorf("got %T, want all items", got)
				}
			case got != c.want:
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// A long text is added to in place. The texts it was before stay what they were,
// whoever still has them.
func TestTextsThatShareTheirBeginningStayApart(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("long", 2_000)
	ctx := expression.Context{JSON: map[string]any{"long": long}}
	for body, want := range map[string]string{
		"[$json.long + 'a'].map(t => [t + 'b', t + 'c', t, t + 'd' + 'e', t + 'b'])[0].map(t => t.slice(8000)).join()":       "ab,ac,a,ade,ab",
		"['b', 'c', 'd'].reduce((l, x) => l.concat(l[l.length - 1] + x), [$json.long + 'a']).map(t => t.slice(8000)).join()": "a,ab,abc,abcd",
		"[$json.long + 'a'].map(t => t + t + t).map(t => t.length + t.slice(-3) + t.slice(8000, 8003))[0]":                   "24003ngaalo",
		"[$json.long + 'a'].map(t => `${t}${t}`).map(t => t === $json.long + 'a' + $json.long + 'a')[0] + ''":                "true",
		"[$json.long + 'a'].map(t => t + '' + '')[0].length + ''":                                                            "8001",
	} {
		if got, err := expression.Evaluate("{{ "+body+" }}", ctx); err != nil || got != want {
			t.Errorf("%s = %.100v (%v), want %q", body, got, err, want)
		}
	}
}

// Positions are characters, not bytes, also in a text that isn't all text.
func TestPositionsInATextAreCharacters(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"", "a", "plain and simple", "añb", "ééééééééééééé", "eight...é", "eight..é.", "😀 one 😀 two", "a\xffb\xc3(c", "ascii first and then\xe2\x82", strings.Repeat("0123456789", 60) + "é" + strings.Repeat("x", 20),
	} {
		runes := []rune(text)
		check := func(body string, want any) {
			t.Helper()
			got, err := expression.Evaluate("{{ "+body+" }}", expression.Context{JSON: map[string]any{"t": text}})
			if err != nil || got != want {
				t.Errorf("%s of %q = %q (%v), want %q", body, text, got, err, want)
			}
		}
		check("$json.t.length", float64(len(runes)))
		check("$json.t.split('').length", float64(len(runes)))
		for _, at := range []int{0, 1, 2, 5, 7, 8, 9, 20, len(runes) - 1, len(runes)} {
			at = max(at, 0)
			char, piece := "", ""
			if at < len(runes) {
				char, piece = string(runes[at]), string(runes[at:min(at+3, len(runes))])
			}
			check("$json.t.charAt("+strconv.Itoa(at)+")", char)
			check("$json.t.substring("+strconv.Itoa(at+3)+", "+strconv.Itoa(at)+")", piece)
			check("$json.t.slice("+strconv.Itoa(at)+", "+strconv.Itoa(at+3)+")", piece)
			if at < len(runes) {
				check("$json.t["+strconv.Itoa(at)+"]", char)
				check("$json.t.at("+strconv.Itoa(at-len(runes))+")", char)
			}
		}
	}
}

func TestSumsAreWorkedOutFromTheLeft(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]any{
		"1 + 2 + 'a'":                             "3a",
		"'a' + 1 + 2":                             "a12",
		"1 + (2 + 'a') + 3 + 4":                   "12a34",
		"1 + 2 - 3 + 'a' + 1":                     "0a1",
		"null + 1 + true":                         2.0,
		"[1, 2] + 1 + 1":                          "1,211",
		"undefined + 'a' + null":                  "undefinedanull",
		"({ a: 1 }) + [] + 'x'":                   `{"a":1}x`,
		"'' + 1 + '' + 2 + '' + 3 + '' + 4 + ''":  "1234",
		strings.Repeat("1 + ", 5_000) + "'a' + 1": "5000a1",
	} {
		if got, err := expression.Evaluate("{{ "+body+" }}", expression.Context{}); err != nil || got != want {
			t.Errorf("%.60s = %v (%v), want %v", body, got, err, want)
		}
	}
}

// The same by sameValueZero, or by what they hold, whatever the entries are.
func TestRemoveDuplicatesComparesEntriesOfEveryKind(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{
		"list": []any{1.0, "1", int64(1), true, nil, 0.0, false, "", nil, 1, "1", map[string]any{}, map[string]any{}, []any{}},
		"at":   time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC),
	}}
	for body, want := range map[string]string{
		"JSON.stringify($json.list.unique())":                                                   `[1,"1",true,null,0,false,"",{},[]]`,
		"[0 / 0, 0 / 0, 1, 0, -0, undefined, null, undefined].removeDuplicates().length + ''":   "5",
		"[$json.at, $json.at.setZone('Asia/Tokyo'), $json.at.plusDays(1)].unique().length + ''": "2",
	} {
		if got, err := expression.Evaluate("{{ "+body+" }}", ctx); err != nil || got != want {
			t.Errorf("%s = %v (%v), want %s", body, got, err, want)
		}
	}
}

// match() keeps its last pattern, compiled. It must not answer for another one.
func TestMatchReadsThePatternOfEachCall(t *testing.T) {
	t.Parallel()
	body := "{{ ['a1', '[0-9]', 'b2', 'x', '^b', '^b'].map(p => ('b2 a1'.match(p) ?? ['-'])[0]).join() }}"
	if got, err := expression.Evaluate(body, expression.Context{}); err != nil || got != "a1,2,b2,-,b,b" {
		t.Errorf("%s = %v (%v)", body, got, err)
	}
}

// An error ends up in the execution's log and in front of people. It names what
// is wrong, and not everything the item holds.
func TestErrorsLeaveThePayloadOut(t *testing.T) {
	t.Parallel()
	ctx := itemsContext(3, 10)
	ctx.JSON = map[string]any{"list": []any{"secret"}, "object": map[string]any{"key": "secret"}, "text": strings.Repeat("é", 5_000)}
	for body, want := range map[string]string{
		"$json.list.toDateTime()":                 "a list is not a date",
		"$json.object.toDateTime()":               "an object is not a date",
		"$json.text.toDateTime()":                 "…",
		"DateTime.fromFormat($json.text, 'yyyy')": "…",
		"$now.setZone($json.text)":                "…",
		"$($json.text)":                           "…",
		"$items('X', $json.list)":                 "names output a list of node",
		"$('X').first(0, $json.object)":           "names run an object of node",
		"$items($json.text)":                      "…",
		"$json.text.toDateTime($json.text)":       "the pattern is longer",
	} {
		_, err := expression.Evaluate("{{ "+body+" }}", ctx)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") || len(err.Error()) > 500 || !utf8.ValidString(err.Error()) {
			t.Errorf("%s: error %.300v, want one that says %q", body, err, want)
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

// Reading an expression takes a time that follows its length.
func TestALongExpressionIsReadInOneGo(t *testing.T) {
	t.Parallel()
	var object, constants strings.Builder
	for index := range 9_000 {
		fmt.Fprintf(&object, "a%d: 1, ", index)
	}
	for index := range 900 {
		fmt.Fprintf(&constants, "const a%d = %d; ", index, index)
	}
	for name, body := range map[string]string{
		"an object": "{ " + object.String() + "}",
		"constants": "(() => { " + constants.String() + strings.Repeat("{ const x = String(1); } ", 4_000) + "return a1; })()",
	} {
		started := time.Now()
		if _, err := expression.Evaluate("{{ "+body+" }}", expression.Context{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if took := time.Since(started); took > time.Second {
			t.Errorf("%s of %d bytes took %s", name, len(body), took)
		}
	}
}
