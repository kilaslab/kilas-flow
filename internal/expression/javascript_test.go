package expression_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// answers evaluates each body and compares its JSON.
func answers(t *testing.T, ctx expression.Context, cases map[string]string) {
	t.Helper()
	for body, want := range cases {
		got, err := expression.Evaluate("{{ "+body+" }}", ctx)
		if err != nil {
			t.Errorf("%s: %v, want %s", body, err, want)
			continue
		}
		if written, err := json.Marshal(got); err != nil || string(written) != want {
			t.Errorf("%s = %s (%v), want %s", body, written, err, want)
		}
		if _, err := expression.Inspect("{{ " + body + " }}"); err != nil {
			t.Errorf("%s works, and Inspect refuses it: %v", body, err)
		}
	}
}

// refuses evaluates each body for its error.
func refuses(t *testing.T, ctx expression.Context, cases map[string]string) {
	t.Helper()
	for body, want := range cases {
		if got, err := expression.Evaluate("{{ "+body+" }}", ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v (%v), want an error that says %q", body, got, err, want)
		}
	}
}

// What the most used templates of n8n write, one of each kind.
func TestWhatTemplatesWriteWorks(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{
		JSON: map[string]any{
			"output":  "```json\n{\"a\": 1}\n```",
			"url":     "https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=3",
			"title":   "Hello, World! (Part 2)",
			"pubDate": "Tue, 05 Mar 2024 10:20:30 GMT",
			"tags":    []any{"a", "b", "a"},
			"data":    []any{map[string]any{"name": "Ada", "n": 1.0}, map[string]any{"name": "Bob", "n": 2.0}},
			"text":    "Line one.\n\n\nLine 'two'",
			"path":    "in/box/file.pdf",
			"price":   1234.5,
			"empty":   "",
		},
		Now: time.Date(2024, 3, 5, 10, 20, 30, 0, time.UTC), Timezone: "Asia/Jakarta",
	}
	answers(t, ctx, map[string]string{
		"$json.output.replace(/```json|```/g, '').trim().parseJson()":                                                                             `{"a":1}`,
		`$json.url.match(/(?:v=|\/)([0-9A-Za-z_-]{11}).*/)[1]`:                                                                                    `"dQw4w9WgXcQ"`,
		`$json.url.match(/[?&]v=(?<id>[^&]+)/)?.groups?.id`:                                                                                       `"dQw4w9WgXcQ"`,
		`$json.title.toLowerCase().replace(/[^\w\s-]/g, '').replace(/\s+/g, '-')`:                                                                 `"hello-world-part-2"`,
		`$json.text.replace(/\n{2,}/g, '\n').split(/\n/).length`:                                                                                  `2`,
		`$json.text.replaceAll(/['"{}]/g, m => '\\' + m).slice(-7)`:                                                                               `"\\'two\\'"`,
		"new Date($json.pubDate).getTime()":                                                                                                       `1709634030000`,
		"new Date($json.pubDate).toISOString().split('T')[0]":                                                                                     `"2024-03-05"`,
		"new Date(Date.now() - 3 * 24 * 60 * 60 * 1000).toISOString()":                                                                            `"2024-03-02T10:20:30.000Z"`,
		"new Date($json.pubDate).toLocaleDateString('en-US', { month: 'long', day: 'numeric', year: 'numeric' })":                                 `"March 5, 2024"`,
		"new Date(new Date().setDate(new Date().getDate() - 1)).toLocaleDateString('en-GB', { day: '2-digit', month: 'short', year: 'numeric' })": `"04 Mar 2024"`,
		"(() => { const y = new Date(); y.setDate(y.getDate() - 1); return `after:${y.getFullYear()}/${y.getMonth() + 1}/${y.getDate()}`; })()":   `"after:2024/3/4"`,
		"new Date($json.pubDate).format('yyyy-MM')":                                                                                               `"2024-03"`,
		"new Date(2024, 0, 1).toISOString()":                                                                                                      `"2023-12-31T17:00:00.000Z"`,
		"$json.price.toLocaleString()":                                                                                                            `"1,234.5"`,
		"$json.price.toLocaleString('en-US', { style: 'currency', currency: 'USD' })":                                                             `"$1,234.50"`,
		"$now.toLocaleString({ weekday: 'long' })":                                                                                                `"Tuesday"`,
		"$now.toLocaleString(DateTime.DATE_MED)":                                                                                                  `"Mar 5, 2024"`,
		"({ ...$json.data[0], n: 5, $json: undefined })":                                                                                          `{"n":5,"name":"Ada"}`,
		"$json.data.reduce((all, row) => ({ ...all, [row.name]: row.n }), {})":                                                                    `{"Ada":1,"Bob":2}`,
		"Object.fromEntries(Object.entries($json.data[0]).filter(([key]) => !['n'].includes(key)))":                                               `{"name":"Ada"}`,
		"$json.data.map(({ name }, i) => `${i} - ${name}`).join('; ')":                                                                            `"0 - Ada; 1 - Bob"`,
		"[...new Set($json.tags)].map(tag => `#${tag}`).join(' ')":                                                                                `"#a #b"`,
		"Object.assign({}, $json.data[0], { n: 0 })":                                                                                              `{"n":0,"name":"Ada"}`,
		"new Array(3).fill('').map((_, i) => $json.title.slice(i * 5, i * 5 + 5))":                                                                `["Hello",", Wor","ld! ("]`,
		"$json.data.map(row => { const key = Object.keys(row)[0]; return `${key}: ${row[key]}`; }).join('\\n')":                                   `"n: 1\nn: 2"`,
		"$json.data.map(function (row) { if (row.n > 1) { return row.name } return null })":                                                       `[null,"Bob"]`,
		"$json.path.split('/').pop()":                                                                                                             `"file.pdf"`,
		"$ifEmpty($json.empty, 'none') + $if($json.price > 1000, '!', '?')":                                                                       `"none!"`,
		"$json.data[0].keys().length + $json.data[0].values().length":                                                                             `4`,
		"$json.title.urlEncode()":                                                                                                                 `"Hello%2C%20World!%20(Part%202)"`,
		"[$json.empty, 'x', null].compact()":                                                                                                      `["x"]`,
		"typeof $json.price === 'number' ? 'n' : typeof missing":                                                                                  `"n"`,
		"$json.data // the rows\n .length /* how many */":                                                                                         `2`,
		"$json.data.length;":                             `2`,
		"$json.path.replace(/(\\w+)\\/(\\w+)/, '$2/$1')": `"box/in/file.pdf"`,
		"$json.tags.isNotEmpty() && $now.isWeekend()":    `false`,
		"String.fromCharCode(72, 105, 55357, 56832)":     `"Hi😀"`,
	})
}

func TestARegularExpressionIsReadAsJavaScriptReadsIt(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"s": "a/b '}' {{x}} 12", "n": 12.0, "crlf": "a\r\nb"}}
	answers(t, ctx, map[string]string{
		// A `/` is a division after a value, and the start of a pattern elsewhere.
		"$json.n / 2 / 3": `2`,
		"($json.n) / 2 + [4][0] / 2 + 'a'.length /1": `9`,
		"$json.s.split(/[/'}]+/).length":             `4`,
		"/}}/.test($json.s) && /'/.test($json.s)":    `true`,
		"$json.s.replace(/\\{\\{(.*?)}}/, '<$1>')":   `"a/b '}' \u003cx\u003e 12"`,
		"`${$json.s.replace(/[}'`]/g, '')}!`":        `"a/b  {{x 12!"`,
		// The match beside its groups.
		"(m => m && m.index + m.groups.n + m.input.length)('ab12'.match(/(?<n>\\d+)/))":    `"2124"`,
		"'aXbX'.search(/X/) + 'aXbX'.search('b')":                                          `3`,
		"/(?<y>\\d{4})-(?<m>\\d\\d)/.exec('on 2024-03')?.groups":                           `{"m":"03","y":"2024"}`,
		"[...'a1b2'.matchAll(/([a-z])(\\d)/g)].map(([, letter, digit]) => digit + letter)": `["1a","2b"]`,
		"['x1', 'y'].filter(t => /\\d/g.test(t))":                                          `["x1"]`,
		"new RegExp('B', 'i').test('abc') && RegExp('^a').test('abc')":                     `true`,
		"String(/a\\/b/gi)": `"/a\\/b/gi"`,
		// An emoji is two halves without the flag u, and whole with it.
		"'a😀b'.replace(/[^a-z]/g, '')":   `"ab"`,
		"'a😀b'.replace(/[^a-z]/g, '_')":  `"a__b"`,
		"'a😀b'.replace(/[^a-z]/gu, '_')": `"a_b"`,
		"'a😀b'.match(/./gu)":             `["a","😀","b"]`,
		"'café'.replace(/\\p{L}/gu, '')": `""`,
		// A match taken apart, and a copy of one, which is a plain list.
		"(({ index, groups: { n }, 0: all }) => [index, n, all])('ab12'.match(/b(?<n>\\d)/))": `[1,"1","b1"]`,
		"[...'ab'.match(/b/)].index ?? 'none'":                                                `"none"`,
		"'ab'.match(/b/).concat('c')":                                                         `["b","c"]`,
	})
	refuses(t, ctx, map[string]string{
		"'ab'.replace(/a(?=b)/, '')":    "looks ahead",
		"'ab'.replace(/(?<!a)b/, '')":   "looks back",
		"'aa'.replace(/(a)\\1/, '')":    "matches a group again",
		"'aa'.replace(/a/y, '')":        "the flag y",
		"'aa'.replace(/a/gg, '')":       "the flag g twice",
		"'aa'.replace(/(a*)*/, '')":     "can match nothing",
		"'aa'.replace(/a{2000}/, '')":   "more than 1000 times",
		"'aa'.replace(/(a/, '')":        "does not close a group",
		"'aa'.replace(/a/)":             "takes at least 2 argument",
		"'aa'.replace(/a, '')":          "not closed",
		"'aa'.replaceAll(/a/, '')":      "needs the flag g",
		"'aa'.replace(/a/, String)":     "a function of your own",
		"'a😀'.match(/./g)":              "in half",
		"$json.crlf.replace(/^b/m, '')": `take out the \r first`,
		"/a/":                           "not a parameter value",
		"({ a: /a/ })":                  "not a parameter value",
		"'ab'.matchAll(/a/g)":           "gives no list",
		"[/a/g].map(r => r.test('a'))":  "leave out the g",
		"'abab'.match(/(?:(a)|b)+/)":    "not every turn fills",
		"'a'.match(/\\p{Emoji}/u)":      `the class \p{Emoji}`,
		"'a'.match(/\\p{L}/)":           "needs the flag u",
	})
}

func TestAPatternMatchesInATimeThatFollowsTheText(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"a": strings.Repeat("a", 30_000), "report": strings.Repeat("Ada Lovelace, 12 May 1842: \"notes\"\n", 40_000)}}
	answers(t, ctx, map[string]string{
		// Where a matcher that goes back takes for ever.
		"/^(a+)+$/.test($json.a + 'b')":                                                            `false`,
		"$json.report.replace(/\\s+/g, ' ').length":                                                `1400000`,
		"$json.report.replace(/\"/g, '').length":                                                   `1320000`,
		"$json.report.replace(/[^a-z]/gi, '').length":                                              `760000`,
		"$json.report.split(/\\n/).length":                                                         `40001`,
		"$json.report.match(/\\d{4}/g).length":                                                     `40000`,
		"$json.report.slice(0, 35000).split('\\n').filter(l => /^\\w+ \\w+, \\d+/.test(l)).length": `1000`,
	})
}

func TestADateIsJavaScriptsOwn(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{Now: time.Date(2024, 3, 5, 20, 20, 30, 0, time.UTC), Timezone: "Asia/Jakarta"}
	answers(t, ctx, map[string]string{
		// Its day is the day of the workflow's zone, as that of $now.
		"new Date().getDate() + '/' + $now.day":      `"6/6"`,
		"new Date('2024-03-05').getHours()":          `7`,
		"new Date('2024-03-05T00:00').toISOString()": `"2024-03-04T17:00:00.000Z"`,
		"new Date()": `"2024-03-05T20:20:30.000Z"`,
		"({ at: new Date(0), none: new Date('x' - 1) })":               `{"at":"1970-01-01T00:00:00.000Z","none":null}`,
		"new Date($now).getTime() === $now.toMillis()":                 `true`,
		"new Date(0).toDateTime().plus({ days: 1 }).toISODate()":       `"1970-01-02"`,
		"DateTime.fromJSDate(new Date(0)).toISODate()":                 `"1970-01-01"`,
		"new Date(0) < new Date(1) && new Date(1) - new Date(0) === 1": `true`,
		// Setting one changes it, and not another made of it.
		"(() => { const a = new Date(0), b = new Date(a); a.setFullYear(2000); return [a.getFullYear(), b.getFullYear()]; })()": `[2000,1970]`,
	})
	refuses(t, ctx, map[string]string{
		"new Date('05.03.2024')":                 "cannot read",
		"`at ${new Date()}`":                     "name of its time zone",
		"new Date(NaN2).toISOString()":           "NaN2 is not defined",
		"new Date('x' - 1).toISOString()":        "invalid date",
		"new Date().plus({ days: 1 })":           "needs a date such as $now",
		"$now.getTime()":                         "needs a Date",
		"new Date().toLocaleDateString('de-DE')": "'en-US' only",
		"(12).toLocaleString('id-ID')":           "'en-US' only",
		"Date()":                                 "not an allowed function",
	})
}

func TestStatementsStayInsideAFunction(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"list": []any{3.0, 1.0, 2.0}, "o": map[string]any{"a": 1.0}}}
	answers(t, ctx, map[string]string{
		"$json.list.map(x => { const y = x * 2; return y })":                                       `[6,2,4]`,
		"$json.list.map(x => { if (x > 2) return 'big'; else if (x > 1) { return 'mid' } })":       `["big",null,"mid"]`,
		"(() => {\n const a = 1\n const b = a + 1\n return b\n})()":                                `2`,
		"(() => { const f = n => n < 2 ? 1 : n * 3; return f(5) + f(1); })()":                      `16`,
		"(() => { const x = 1; { const x = 2; } return x; })()":                                    `1`,
		"(({ a, b = 2, ...rest }) => [a, b, rest])({ a: 1, c: 3 })":                                `[1,2,{"c":3}]`,
		"(([first, , ...others]) => [first, others])('abcd')":                                      `["a",["c","d"]]`,
		"[2 ** 3, 2 ** 3 ** 2, 2 * 3 ** 2, 2 ** -1, (-2) ** 2, 8 ** (1 / 3), -(2 ** 2), '2' ** 2]": `[8,512,18,0.5,4,2,-4,4]`,
		// What was an object before is one still.
		"$json.list.map(x => {a: x, b: 1})[0]": `{"a":3,"b":1}`,
		"$json.list.map(x => {}).length":       `3`,
		"$json.list.map(typeof => typeof + 1)": `[4,2,3]`,
		"$json.list.map(new => new / 1)":       `[3,1,2]`,
		// What an object holds under the name of a method is a field.
		"[typeof $json.o.first, typeof $json.o.keys, typeof $json.o?.a]": `["undefined","undefined","number"]`,
	})
	refuses(t, ctx, map[string]string{
		"const a = 1":    "unsupported syntax",
		"-2 ** 2":        "put brackets",
		"typeof 2 ** 2":  "put brackets",
		"$json.list; 1":  "statement separator",
		"$json.list = 1": "cannot assign",
		"(() => { let a = 1; a = 2; return a })()":            "cannot assign",
		"(() => { for (const x of $json.list) {} })()":        "cannot have a for",
		"(() => { while (true) {} })()":                       "cannot have a while",
		"(() => { const a = 1; const a = 2; })()":             "declares a twice",
		"(() => { const a = b; const b = 1; return a })()":    "before it has a value",
		"(() => { $json.list.push(1) })()":                    "push()",
		"(() => { const s = $json.list.sort(); return s })()": "use a copy",
		"(() => { $json.list.map(x => x) })()":                "does nothing",
		"(({ a: { b } }) => b)({})":                           "cannot take undefined apart",
		"$json.list.pop()":                                    ".at(-1)",
		"Object.assign($json.o, { b: 1 })":                    "begin with a new one",
		"new Set($json.list)":                                 "is not a list",
		"new Map()":                                           "only a new Date",
		"[...$json.o]":                                        "needs a list to expand",
		"new Set([$json.o]).has($json.o)":                     "whether two objects are one",
		"typeof $json.list.map":                               "ask for the type of the value",
		"[...$json.list.keys()]":                              "keys() needs an object",
	})
}

// Nothing an expression does changes what other items and nodes read, by whatever
// name it calls a function.
func TestTheItemStaysAsItIs(t *testing.T) {
	t.Parallel()
	list, object := []any{3.0, 1.0, 2.0}, map[string]any{"a": 1.0}
	ctx := expression.Context{JSON: map[string]any{"list": list, "o": object}}
	for body, want := range map[string]string{
		"[Object].map(o => o.assign($json.o, { b: 2 }))":            `[{"a":1,"b":2}]`,
		"(true ? Object : 0).assign($json.o, { self: $json.o })":    `{"a":1,"self":{"a":1}}`,
		"[DateTime.DATE_MED].map(d => [Object][0].assign(d, {}).x)": `[null]`,
		"$json.list.sort().concat($json.list.reverse())":            `[1,2,3,2,1,3]`,
		"[...$json.list].fill(0).concat($json.list)":                `[0,0,0,3,1,2]`,
		"$json.o.removeField('a')":                                  `{}`,
	} {
		answers(t, ctx, map[string]string{body: want})
		if left, _ := json.Marshal(ctx.JSON); string(left) != `{"list":[3,1,2],"o":{"a":1}}` {
			t.Fatalf("%s left %s", body, left)
		}
	}
}

// How many arguments a spread hands over is known only when it runs.
func TestASpreadWithTooFewArgumentsIsAnError(t *testing.T) {
	t.Parallel()
	refuses(t, expression.Context{}, map[string]string{
		"[1].some(...[])":             "some() takes at least 1 argument",
		"parseInt(...[])":             "parseInt() takes at least 1 argument",
		"JSON.stringify(...[])":       "stringify() takes at least 1 argument",
		"'a'.replace('a', ...[])":     "replace() takes at least 2 argument",
		"new Date().setMonth(...[])":  "setMonth() takes at least 1 argument",
		"[Object].map(o => o.keys())": "keys() takes at least 1 argument",
		"new RegExp(...[]).test('a')": "RegExp() takes at least 1 argument",
		"new Set(...[1, 2]).size":     "only meaningful inside a function call",
	})
	answers(t, expression.Context{}, map[string]string{
		"'5'.padStart(...[3, '0', 'x'])":            `"005"`,
		"Math.max(...[])":                           `null`,
		"new Date(0).setMilliseconds(...[1, 2, 3])": `1`,
	})
}

func TestTooManyNamesAreRefused(t *testing.T) {
	t.Parallel()
	names := "a" + strings.Repeat(", a", 1_000)
	refuses(t, expression.Context{}, map[string]string{
		"((" + names + ") => 1)()":     "more than 1000 parameters",
		"(({ " + names + " }) => 1)()": "more than 1000 parameters",
		"(() => { " + strings.Repeat("{ const a = 1 } ", 10) + "const [" + names + "] = []; })()": "more than 1000 parameters",
	})
}

func TestTheFunctionsN8nAdds(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{"o": map[string]any{"b": 2.0, "a": 1.0, "n": nil}, "l": []any{1.0, 2.0, 3.0, 4.0, 5.0}}}
	answers(t, ctx, map[string]string{
		"$max(1, 5, 3) + $min(4, 2)": `7`,
		"$ifEmpty([], 1) + $ifEmpty({}, 2) + $ifEmpty(null, 3) + $ifEmpty(0, 4)": `6`,
		"$json.o.keys()":   `["a","b","n"]`,
		"$json.o.values()": `[1,2,null]`,
		"[$json.o.hasField('n'), $json.o.hasOwnProperty('x')]":         `[true,false]`,
		"$json.o.removeField('n')":                                     `{"a":1,"b":2}`,
		"$json.l.chunk(2)":                                             `[[1,2],[3,4],[5]]`,
		"$json.l.toReversed().toSorted((a, b) => a - b).join('')":      `"12345"`,
		"'é a'.urlEncode() + 'a%20b'.urlDecode()":                      `"%C3%A9%20aa b"`,
		"'a/b?c'.urlEncode(true)":                                      `"a/b?c"`,
		"'héllo'.base64Encode()":                                       `"aMOpbGxv"`,
		"'aMOpbGxv'.base64Decode()":                                    `"héllo"`,
		"'a'.hash()":                                                   `"0cc175b9c0f1b6a831c399e269772661"`,
		"'a'.hash('sha256').slice(0, 8)":                               `"ca978112"`,
		"'<p>Hi <b>there</b></p>'.removeTags()":                        `"Hi there"`,
		"'say \"hi\"'.quote()":                                         `"\"say \\\"hi\\\"\""`,
		"[(2.567).round(1), (2.4).ceil(), (-2.4).floor(), (-3).abs()]": `[2.6,3,-3,3]`,
		"[(4).isEven(), (4).isOdd()]":                                  `[true,false]`,
		"'abcdef'.substr(-3, 2)":                                       `"de"`,
		"'añ'.charCodeAt(1)":                                           `241`,
		"[1].randomItem()":                                             `1`,
		"new Date('2024-03-09').isWeekend()":                           `true`,
		"[Number.isNaN(0 / 0), Math.random() < 1]":                     `[true,true]`,
	})
	refuses(t, ctx, map[string]string{
		"$max('a')":                  "needs numbers",
		"$jmespath($json, 'a')":      "$jmespath is not available",
		"'{a'.parseJson()":           "could not read the text",
		"'a'.hash('sha3')":           "hash() knows",
		"'%'.base64Decode()":         "no text in Base64",
		"[{ a: '' }].compact()":      "use filter()",
		"$json.missing.isNotEmpty()": "cannot read isNotEmpty() of undefined",
		"'a'.keys()":                 "keys() needs an object",
	})
}
