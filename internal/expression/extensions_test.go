package expression_test

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func TestN8nsFunctionsForText(t *testing.T) {
	t.Parallel()
	answers(t, expression.Context{Timezone: "Asia/Jakarta"}, map[string]string{
		"'quick a brown FOX'.toTitleCase()":                 `"Quick a Brown FOX"`,
		"'a tale of two cities: the'.toTitleCase()":         `"A Tale of Two Cities: The"`,
		"'well-known node.js, élan'.toTitleCase()":          `"Well-Known node.js, Élan"`,
		"'quick! brown FOX'.toSentenceCase()":               `"Quick! Brown fox"`,
		"' élan  VITAL? yes'.toSentenceCase()":              `" Élan  vital? Yes"`,
		"'quick brown $FOX'.toSnakeCase()":                  `"quick_brown_fox"`,
		"'dunia-KU,  foo_bar'.toSnakeCase()":                `"dunia_ku__foo_bar"`,
		"'hello big-world'.toCamelCase()":                   `"helloBigWorld"`,
		"'myVarName x2y'.toCamelCase()":                     `"myVarNameX2y"`,
		"'déjà Ñandú ß Æ “x”…'.replaceSpecialChars()":       `"deja Nandu ss AE \"x\"..."`,
		"'e\u0301 日本 😀'.replaceSpecialChars()":              `"e 日本 😀"`,
		"'*bold*, [link]()'.removeMarkdown()":               `"bold, link"`,
		"'# J\\n\\nx **b** `c` ~~s~~'.removeMarkdown()":     `"J\n\nx b c s"`,
		"'- a\\n- b\\n1. c'.removeMarkdown()":               `"a\nb\nc"`,
		"'2*3*4 snake_case_name <b>x</b>'.removeMarkdown()": `"234 snake_case_name x"`,
		"'![a](b.png) > 1'.removeMarkdown()":                `"a \u003e 1"`,
		"['me@example.com', 'me@example.com\\n', ' me@x.id', 'mailto:me@x.id', 'a@b', 'a..b@x.id', 'a@x.id;'].map(x => x.isEmail())":              `[true,true,false,false,false,false,false]`,
		"['https://n8n.io', 'n8n.io', 'hello', 'http://localhost:3000/a b', 'ftp://x.id', 'https://', 'mailto:a@b.id'].map(x => x.isUrl())":       `[true,false,false,false,true,false,false]`,
		"['n8n.io', 'http://n8n.io', 'hello', 'a.b.co.id', 'x.id/a', '1.2.3.4', '-a.id'].map(x => x.isDomain())":                                  `[true,false,false,true,true,true,false]`,
		"'https://n8n.io/workflows?sort=new#top'.extractUrlPath()":                                                                                `"/workflows"`,
		"['https://x.id', 'https://x.id/v1/../v2/./a', 'https://x.id/a b/é', 'https://x.id/100%/%20', 'x.id/a', ''].map(x => x.extractUrlPath())": `["/","/v2/a","/a%20b/%C3%A9","/100%25/%20",null,null]`,
		// The domain is the address's, and not the first thing with a dot in it.
		"['john.doe@x.co.id', 'mailto:me@x.id', 'https://a.b@x.id/c.d', 'http://localhost:3000', 'see https://a.com/x', 'https://1.2.3.4/x', 'none'].map(x => x.extractDomain())": `["x.co.id","x.id","x.id","localhost","a.com","1.2.3.4",null]`,
		"['12.7', '0012', '-3.9', '12px'].map(x => x.toInt())":                              `[12,12,-3,12]`,
		"'ff'.toInt(16) + (7.1).toInt() + true.toInt()":                                     `263`,
		"['12.7', '-3.9kg'].map(x => x.toFloat())":                                          `[12.7,-3.9]`,
		"'12.7'.toWholeNumber() + '0.5'.toDecimalNumber()":                                  `12.5`,
		"'2026-02-01'.toDate()":                                                             `"2026-02-01T00:00:00.000Z"`,
		"'2026-02-01T00:00:00Z'.toDate().getTime()":                                         `1769904000000`,
		"'Fri, 29 Mar 2024 18:08:01 +0100'.toDateTime().toMillis()":                         `1711732081000`,
		"('10:30'.toDateTime().toMillis() - $today.toMillis()) / 60000":                     `630`,
		"'23:59:30.5'.toDateTime().toFormat('HH:mm:ss.SSS')":                                `"23:59:30.500"`,
		"[(1234.567).toInt(), (2.5).toInt(), (-3.9).toInt(), (-2.5).toInt()]":               `[1235,3,-4,-3]`,
		"[(4503599627370497).toInt(), Math.round(0.49999999999999994)]":                     `[4503599627370497,0]`,
		"'1711732132990'.toDateTime().toMillis()":                                           `1711732132990`,
		"({ name: 'Mr Nathan', city: 'hanoi', q: 'a&b', n: 1, no: undefined }).urlEncode()": `"city=hanoi\u0026n=1\u0026name=Mr+Nathan\u0026q=a%26b"`,
	})
	refuses(t, expression.Context{}, map[string]string{
		"'abc'.toInt()":             `toInt() cannot read a number in "abc"`,
		"'1,5'.toFloat()":           `toFloat() cannot read a number in "1,5"`,
		"[1].toInt()":               "toInt() cannot read a number in a list",
		"'next week'.toDate()":      "cannot read",
		"(5).toTitleCase()":         "toTitleCase() needs a string",
		"'1711732132'.toDateTime()": "is not a date",
		"'25:30'.toDateTime()":      "is not a date",
	})
}

func TestN8nsFunctionsForListsAndObjects(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{JSON: map[string]any{
		"l":    []any{3.0, 1.0, 2.0, 2.0},
		"rows": []any{map[string]any{"a": 1.0, "b": 2.0}, map[string]any{"a": 3.0}, 5.0, map[string]any{"b": 2.0, "a": 1.0}},
	}}
	answers(t, ctx, map[string]string{
		"[$json.l.average(), $json.l.max(), $json.l.min(), [].average(), ['1', 2].max()]": `[2,3,1,0,2]`,
		"$json.l.append(9, [8])":                                                            `[3,1,2,2,9,[8]]`,
		"$json.l.difference([1, '3'])":                                                      `[3,2]`,
		"$json.l.intersection([7, 2, 1])":                                                   `[1,2]`,
		"$json.l.union([7, 1])":                                                             `[3,1,2,7]`,
		"$json.rows.union([{ a: 3 }])":                                                      `[{"a":1,"b":2},{"a":3},5]`,
		"$json.rows.difference([{ a: 1, b: 2 }])":                                           `[{"a":3},5]`,
		"$json.rows.intersection([{ b: 2, a: 1 }])":                                         `[{"a":1,"b":2}]`,
		"$json.rows.unique()":                                                               `[{"a":1,"b":2},{"a":3},5]`,
		"[{ a: 1 }, { a: '1' }, [1], [1], [[1]]].removeDuplicates()":                        `[{"a":1},{"a":"1"},[1],[[1]]]`,
		"[{ a: 1, b: 1 }, { a: 1, b: 2 }, { b: 3 }, { a: null }].unique('a')":               `[{"a":1,"b":1},{"b":3},{"a":null}]`,
		"[{ a: 1, b: 1 }, { a: 1, b: 2 }, { a: 1, b: 1, c: 1 }].removeDuplicates('a', 'b')": `[{"a":1,"b":1},{"a":1,"b":2}]`,
		"$json.rows.pluck('a')":                                                             `[1,3,1]`,
		"$json.rows.pluck('a', 'b')":                                                        `[[1,2],3,[1,2]]`,
		"[{ k: 'x', v: 1 }, { k: 'y', v: 2 }, { k: 'x', v: 3 }, { k: 'z' }].smartJoin('k', 'v')":                 `{"x":3,"y":2}`,
		"$json.rows.renameKeys('a', 'z', 'b', 'y')[0]":                                                           `{"y":2,"z":1}`,
		"[{ a: 1 }].renameKeys('q', 'z')":                                                                        `[{"a":1}]`,
		"[{ a: 1 }, { b: 2 }].merge([{ c: 3 }])":                                                                 `{"a":1,"c":3}`,
		"[{ a: 1, c: 0 }, { a: 2 }].merge()":                                                                     `{"a":1,"c":0}`,
		"[{ a: 1 }, { b: 2 }].merge([{ a: 5, c: 3 }, { d: 4 }, { e: 5 }])":                                       `{"a":1,"b":2,"c":3,"d":4}`,
		"[{ a: 1 }].mergeIntoObject([{ a: 5 }, { d: 4 }])":                                                       `{"a":1}`,
		"[1, null, '', 0, false, undefined, { a: '' }, { a: '', b: 1 }, []].compact()":                           `[1,0,false,{},{"b":1}]`,
		"({ a: 1, b: '', c: null, d: {}, e: [], f: { g: null, h: 1 }, i: 0, j: false, l: undefined }).compact()": `{"a":1,"f":{"h":1},"i":0,"j":false}`,
		"({ a: 'Mr Nathan', b: 'hanoi', c: 42, d: ['han'] }).keepFieldsContaining('han')":                        `{"a":"Mr Nathan","b":"hanoi"}`,
		"({ a: 'Mr Nathan', b: 'hanoi', c: 42, d: ['han'] }).removeFieldsContaining('Nathan')":                   `{"b":"hanoi","c":42,"d":["han"]}`,
		"({ a: 1, b: 1 }).merge({ a: 2 }, { c: 3 })":                                                             `{"a":2,"b":1,"c":3}`,
		"$json.rows.pluck('a').pop()":                                                                            `1`,
	})
	refuses(t, ctx, map[string]string{
		"['a', 1].average()":                  `average() needs a list of numbers, and entry 0 is "a"`,
		"[1].difference(1)":                   "difference() needs another list",
		"[1].merge([1])":                      "merge() needs lists of objects",
		"({}).merge(1)":                       "merge() of an object needs another object",
		"[{}].renameKeys('a')":                "takes at least 2",
		"[{}].renameKeys('a', 'b', 'c')":      "pairs of names",
		"[{}].unique(1)":                      "names of fields as texts",
		"({ a: 1 }).keepFieldsContaining('')": "a text to look for",
	})
}

func TestN8nsFunctionsForNumbersAndTheRest(t *testing.T) {
	t.Parallel()
	answers(t, expression.Context{}, map[string]string{
		"(123456.789).format('de-DE')":                                         `"123.456,789"`,
		"(123456.789).format('de-DE', { style: 'currency', currency: 'EUR' })": "\"123.456,79\u00a0€\"",
		"(1234.5).format()":                     `"1,234.5"`,
		"(1234567.891).toLocaleString('id-ID')": `"1.234.567,891"`,
		"(1234567.891).toLocaleString('en-IN')": `"12,34,567.891"`,
		"(1234.5).toLocaleString('es-ES')":      `"1234,5"`,
		"(15000).toLocaleString('id', { style: 'currency', currency: 'IDR', maximumFractionDigits: 0 })": "\"Rp\u00a015.000\"",
		"(0.256).toLocaleString('fr-FR', { style: 'percent' })":                                          "\"26\u00a0%\"",
		"(5).toLocaleString(['pt-BR'], { minimumFractionDigits: 2 })":                                    `"5,00"`,
		"[(7).isInteger(), (7.5).isInteger(), Infinity.isInteger()]":                                     `[true,false,false]`,
		"[NaN, Infinity, -Infinity > 0, isNaN(NaN)]":                                                     `[null,null,false,true]`,
		"$average(1, 2, 6) + $average([1, 2, 3])":                                                        `5`,
		"[$not(0), $not('a'), $not([])]":                                                                 `[true,false,false]`,
	})
	refuses(t, expression.Context{}, map[string]string{
		"$average('a')": "$average() needs a list of numbers",
		"(5).toLocaleString('id', { style: 'currency' })": "needs a currency such as 'USD'",
		"$average = 1": "cannot assign",
	})
}

func TestAnotherItemAndThePreviousNode(t *testing.T) {
	t.Parallel()
	items := []map[string]any{{"n": 1.0}, {"n": 2.0}}
	ctx := expression.Context{
		JSON: items[0], Input: map[string][]map[string]any{"main": items},
		NodeItems: map[string]expression.NodeItem{"Up": {Items: []map[string]any{{"v": "a"}, {"v": "b"}}, Paired: map[string]any{"v": "a"}}},
		Previous:  &expression.PreviousNode{Name: "Up", OutputIndex: 1, RunIndex: 2},
	}
	answers(t, ctx, map[string]string{
		`$item(1).$node["Up"].json.v + $item(0).$node["Up"].json.v + $item(1).$json.n`: `"ba2"`,
		`$item(1, 0).$itemIndex`: `1`,
		`[$prevNode.name, $prevNode.outputIndex, $prevNode.runIndex]`: `["Up",1,2]`,
	})
	answers(t, expression.Context{}, map[string]string{`$prevNode.name ?? 'none'`: `"none"`})
	refuses(t, ctx, map[string]string{
		"$item(2).$json":    "this node has 2 items",
		"$item(-1).$json":   "needs the number of an item",
		"$item(0, 4).$json": "reads this run",
	})
	// Where the run knows what each item descends from, it says so.
	ctx.At = func(index int) expression.Context {
		return expression.Context{JSON: items[index], ItemIndex: index, NodeItems: map[string]expression.NodeItem{"Up": {Paired: map[string]any{"v": "paired"}}}}
	}
	answers(t, ctx, map[string]string{`$item(1).$node["Up"].json.v`: `"paired"`})
	inspection, err := expression.Inspect(`{{ $item(0).$node["Up"].json.v }}`)
	if err != nil || len(inspection.NodeNames) != 1 || inspection.NodeNames[0] != "Up" || len(inspection.Unresolved) > 0 {
		t.Errorf("Inspect found %+v (%v), want the node Up", inspection, err)
	}
}

func TestDatesAnswerN8nsQuestions(t *testing.T) {
	t.Parallel()
	ctx := expression.Context{
		JSON: map[string]any{"d": "2026-02-01T09:30:00.000+07:00"}, Timezone: "Asia/Jakarta", Now: time.Date(2026, 2, 2, 3, 0, 0, 0, time.UTC),
	}
	const date = "$json.d.toDateTime()"
	answers(t, ctx, map[string]string{
		"['year', 'month', 'week', 'day', 'hour', 'minute', 'weekday', 'quarter', 'yearDayNumber'].map(x => " + date + ".extract(x))": `[2026,2,5,1,9,30,7,1,32]`,
		date + ".extract()":                    `5`,
		date + ".beginningOf('month').toISO()": `"2026-02-01T00:00:00.000+07:00"`,
		date + ".beginningOf().toISODate()":    `"2026-01-26"`,
		date + ".endOfMonth().toISO()":         `"2026-02-28T23:59:59.999+07:00"`,
		"[" + date + ".isBetween('2026-01-01', $now), " + date + ".isBetween('2026-03-01', '2026-01-01'), " + date + ".isBetween('2026-03-01', '2026-04-01')]": `[true,true,false]`,
		"[" + date + ".isInLast(2, 'days'), " + date + ".isInLast(1, 'hours'), $now.plusDays(1).isInLast(5, 'days')]":                                          `[true,false,false]`,
		"[" + date + ".isYesterday(), $now.isToday(), $now.plusDays(1).isTomorrow(), " + date + ".inFuture(), " + date + ".isDst()]":                           `[true,true,true,false,false]`,
		date + ".diffTo('2026-02-03T09:30:00+07:00')":                                        `-2`,
		date + ".diffTo('2026-02-03T12:00:00+07:00', ['days', 'hours'])":                     `{"days":-2,"hours":-2.5}`,
		date + ".diffToNow('hours')":                                                         `-24.5`,
		"new Date(0).extract('year')":                                                        `1970`,
		date + ".setLocale('id').format('cccc, d LLLL yyyy')":                                `"Minggu, 1 Februari 2026"`,
		date + ".setLocale('fr').plus(2, 'months').startOf('month').toFormat('dd LLL yyyy')": `"01 avr. 2026"`,
		"[" + date + ".setLocale('de-DE').monthLong, " + date + ".setLocale('fr-FR').weekdayShort, " + date + ".setLocale('id').locale]": `["Februar","dim.","id"]`,
		date + ".setLocale('de-DE').toLocaleString({ dateStyle: 'long' })":                                                               `"1. Februar 2026"`,
		date + ".toLocaleString({ dateStyle: 'medium', timeStyle: 'short' })":                                                            `"Feb 1, 2026, 9:30 AM"`,
		date + ".toLocaleString({ month: 'long', locale: 'es' })":                                                                        `"febrero"`,
		date + ".toRelative() + ', ' + " + date + ".toRelativeCalendar()":                                                                `"1 day ago, yesterday"`,
		date + ".toRelative({ locale: 'id', unit: 'hours' })":                                                                            `"24 jam yang lalu"`,
		"DateTime.fromFormat('1 Februari 2026', 'd LLLL yyyy', { locale: 'id' }).toISODate()":                                            `"2026-02-01"`,
	})
	refuses(t, ctx, map[string]string{
		date + ".extract('soul')":                   "does not know the part",
		date + ".isBetween('x', '2026-01-01')":      "is not a date",
		date + ".isInLast('a')":                     "needs a number and a unit",
		date + ".diffTo('2026-01-01', 'fortnight')": "does not know the unit",
		date + ".setLocale('tlh')":                  "in the language",
		date + ".setLocale('ru').toRelative()":      "how long ago a date is in ru-RU",
		date + ".set({ month: 2, weekday: 1 })":     "cannot mix",
		date + ".set({ moon: 2 })":                  "does not know the unit",
		"'2026-01-01'.extract('year')":              "needs a date",
	})
}

// A text that DateTime cannot read is a date that says it is none. Wherever one is
// written out, it is the error that it always was.
func TestADateThatIsNoneCanBeAsked(t *testing.T) {
	t.Parallel()
	answers(t, expression.Context{}, map[string]string{
		"DateTime.fromISO('bad').isValid":                                  `false`,
		"DateTime.fromISO($json.missing).isValid":                          `false`,
		"DateTime.fromISO('bad').isValid ? 'yes' : 'no'":                   `"no"`,
		"DateTime.fromISO('bad').plus({ days: 1 }).startOf('day').isValid": `false`,
		"DateTime.fromISO('2026-02-01').isValid":                           `true`,
		"DateTime.local(2026, 2, 30).invalidReason":                        `"unit out of range"`,
	})
	refuses(t, expression.Context{}, map[string]string{
		"DateTime.fromISO('bad')":                   `"bad" is not a date`,
		"'on ' + DateTime.fromISO('bad')":           `"bad" is not a date`,
		"$now.diff(DateTime.fromISO('bad'))":        `"bad" is not a date`,
		"DateTime.fromISO('bad').toISO() ?? 'none'": `"bad" is not a date`,
		"DateTime.fromISO('bad').toFormat('yyyy')":  `"bad" is not a date`,
		"DateTime.fromISO('bad').year":              `"bad" is not a date`,
		"({ at: DateTime.fromISO('bad') })":         `"bad" is not a date`,
		"JSON.stringify([DateTime.fromISO('bad')])": `"bad" is not a date`,
		"DateTime.fromISO('bad') < DateTime.now()":  `"bad" is not a date`,
		"DateTime.fromISO('bad') == DateTime.now()": `"bad" is not a date`,
		"DateTime.now() - DateTime.fromISO('bad')":  `"bad" is not a date`,
		"Math.max(1, DateTime.fromISO('bad'))":      `"bad" is not a date`,
		"[DateTime.fromISO('bad')].join()":          `"bad" is not a date`,
		"DateTime.fromFormat('x', 'yyyy')":          "could not read the date",
		"'bad'.toDateTime().isValid":                `"bad" is not a date`,
		"DateTime.fromISO(5)":                       "needs an ISO string",
	})
	if got, err := expression.Evaluate("due {{ DateTime.fromISO('bad') }}", expression.Context{}); err == nil {
		t.Errorf("a date that is none is written as %q", got)
	}
}
