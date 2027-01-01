---
title: Expression grammar
description: Every name and function an expression may use, what each returns, and the limits.
sidebar:
  order: 4
---

[Expressions](/concepts/expressions/) shows how to use them. This is the full list. A running server
has its own at `GET /api/v1/expression-grammar`, and that one is right for the server you use.

## Syntax

An expression is JavaScript that computes one value:

- **Values**: numbers, `'…'`, `"…"`, `` `…${…}…` ``, `true`, `false`, `null`, `undefined`, lists,
  objects and [regular expressions](#regular-expressions)
- **Lists and objects**: `[...a, b]`, `{ ...a, name, [key]: 1 }`
- **Access**: `.field`, `["key"]`, `[0]`, `?.field`, `?.[0]`, `?.()`
- **Operators**: `+ - * / % **`, `!`, `typeof`, `=== !== == != < <= > >=`, `&&`, `||`, `??`, `? :` and
  parentheses
- **Calls**: `name(args)`, methods, and `...spread` between the arguments
- **Functions**: `x => …`, `({ name }) => …`, `([first, ...rest]) => …` and `function (x) { … }`, for
  `map`, `filter`, `reduce` and the like, or called at once: `(() => { … })()`
- **`new`**: `new Date()`, `new RegExp()`, `[...new Set(list)]` and `new Array(3).fill(0)`
- **Comments**: `// …` and `/* … */`

```
{{ $json.items.filter(i => i.price > 10).map(i => i.name) }}
{{ $json.nickname ?? $json.name }}
{{ `Order ${$json.id} shipped` }}
{{ $json.title.toLowerCase().replace(/[^a-z0-9]+/g, '-') }}
{{ ({ ...$json, sent: true }) }}
```

Between `{ }`, a function may have `const`, `let` and `var`, `if` and `else`, and `return`:

```
{{ $json.rows.map(r => { const total = r.price * r.count; return `${r.name}: ${total}` }) }}
```

These fail the node: loops, assignment (`=`, `+=`, `++`), the comma operator, `**`, `class`,
`import`, `instanceof`, `this`, a parameter `(...all)`, `new` of anything else, and any name that is not
on this page. Functions that change a list, such as `push`, are missing too: write `[...list, entry]`. A
function that does not exist fails the node even in a branch of `? :` that is not taken.

### Regular expressions

`/…/flags` and `new RegExp(text, flags)` work in `match`, `matchAll`, `replace`, `replaceAll`, `split`,
`search`, `test` and `exec`, with the flags `g`, `i`, `m`, `s` and `u`. The new text of `replace` may use
`$1`, `$<name>` and `$&`, or be a function:

```
{{ $json.url.match(/[?&]id=([^&]+)/)?.[1] }}
{{ $json.text.replace(/(\w+)@(\w+)/g, '$2 at $1') }}
{{ [...$json.text.matchAll(/#(\w+)/g)].map(m => m[1]) }}
```

The answers are JavaScript's. Some patterns are an error instead, which names what it can't do:

- looking ahead or behind, `(?=…)`, `(?!…)`, `(?<=…)` and `(?<!…)`
- matching a group again, `\1` and `\k<name>`
- the flags `y`, `d` and `v`
- an emoji without the flag `u`, where the pattern would cut it in half

Time grows only with the length of the text, so no pattern can hang a run.

### Limits

| Limit | Value |
| --- | --- |
| Length of one expression | 128 KiB |
| Nesting | 1,000 levels |
| Work in one evaluation | 10 million steps |
| Texts, lists and objects it makes and still holds | 128 MiB |
| The value it hands back | 256 MiB |
| Arrow functions that call each other | 10,000 operations deep |
| Parameters and constants a function can read | 1,000 |
| Depth of a value written as text or handed back | 10,000 levels |
| Text that `repeat`, `padStart` and `padEnd` build | 16 MiB |
| A regular expression | 64 KiB, or 100,000 parts with every `{n}` written out, and `{n}` up to 1,000 |
| Pattern that a date is written in, or read with | 10,000 bytes, or 200 characters |

An expression that reaches a limit fails the node, and the error names the limit. The 128 MiB are what the
expression makes, not what it reads from the item. A step is one operation or a stretch of text: 2,000
bytes to copy, 100 to change case, 8 to match against a pattern. A report over 40,000 rows stays within 128 MiB
and 10 million steps. For more, split the work across items or nodes.

The 128 MiB are the default of
[`execution.expression_memory_mb`](/operate/configuration-reference/#executionexpression_memory_mb), and the
result may take twice as much. A server with less than 2 GiB of memory allows about a sixteenth of its memory.

An expression also ends when its node's or run's time is up. Large ones take turns, so a busy server makes
them wait. When a server is nearly out of memory, it stops the runs whose expressions made the most.

## Names

| Name | What it gives |
| --- | --- |
| `$json` | The current item's fields |
| `$binary` | The current item's [files](#files) |
| `$input` | `.item`, `.first()`, `.last()`, `.all()` and `.isExecuted`. `$input.main[0].field` reads an input by name. |
| `$('Name')`, `$node["Name"]`, `$items('Name')` | [An earlier node](#earlier-nodes) |
| `$env.KEY` | A [server variable](/concepts/expressions/#environment-variables) that starts with `KILASFLOW_WORKFLOW_ENV_` |
| `$vars.KEY` | A [variable](#variables) |
| `$execution` | `.id`, `.mode`, `.test` (true in a [test run](/guides/test-runs/)), `.resumeUrl`, `.approvalUrl`, `.resumeFormUrl` |
| `$workflow` | `.id`, `.name`, `.active` |
| `$itemIndex` | The current item's position, from 0 |
| `$runIndex` | The current run of this node, from 0 |
| `$now`, `$today` | This moment, and the start of today. Both stay the same within one node. |
| `$fromAI('name')` | What an AI agent fills in. It is an error outside an agent's tool. `$fromai` and `$fromAi` work too. |
| `$tool.name`, `$tool.parameters` | The tool an agent wants to use. It is an error outside a [Human Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs). |

`$input.params` is undefined. `$jmespath()` always fails, because it is not implemented. `$parameter`,
`$value` and `$credentials` work only in the requests of a [node pack](/reference/node-packs/).

`$if(test, yes, no)`, `$ifEmpty(value, instead)`, `$max(…)` and `$min(…)` are functions. `$ifEmpty`
counts `null`, `undefined`, `''`, `[]` and `{}` as empty.

### Earlier nodes

| Form | What it gives |
| --- | --- |
| `$('Name').item` | The item this one came from, or an error that says why there is none |
| `$('Name').first(branch?, run?)`, `.last(…)`, `.all(…)` | Its first item, its last, or all |
| `$('Name').params` | The node's own settings |
| `$('Name').isExecuted` | Whether it ran |
| `$items('Name', output?, run?)` | Its items as a list, from output 0 unless you name another. `$items()` is this node's input. |
| `$node["Name"].json.field`, `$node["Name"].field` | A field of the matching item: the one this item came from, or else the one at the same position |

- **`branch`** is the output's number. `.all(1)` reads an IF's *false* branch. Without it you get the
  output that leads to this node, or the first output when none does.
- **`run`** can only be the node's latest, by its number or as `-1`. An earlier run is an error, and so
  is an output the node does not have.
- **`$node["Name"]`** can give the wrong item when a node in between lost the link between items. Prefer
  `$('Name').item`.

`$('Name')` and `$items('Name')` fail when the node has no output in this run:

| Message | What to fix |
| --- | --- |
| `$('Nope'): no node named "Nope" in this workflow` | The name in the expression |
| `$('Yes'): node "Yes" did not run before this one in this execution, so it has no output to read` | The order of the nodes, or the branch |

`$node["Name"]` gives `null` for an unknown name.

### Files

`$binary.data` is the file in the field `data`. It has `fileName`, `fileExtension`, `mimeType` and
`fileSize`, in bytes:

```
{{ $binary.data.fileName }}
{{ $binary.data?.mimeType?.startsWith('image/') }}
{{ Object.keys($binary).length }}
```

Every item has the same under `.binary`: `$input.item.binary`, `$input.all()[0].binary`,
`$('Name').item.binary`, `$('Name').first().binary`. A file or a field that is not there is `undefined`.
If the item's data has a field named `binary`, that field is read there, and `$binary` still reads the files.
An expression cannot read what is in the file.

A whole item, as in `{{ $input.item }}` or `JSON.stringify($input.all())`, comes without its files.

### Variables

A tenant's variables are pairs of a key and a text that every workflow reads as `{{ $vars.API_BASE }}`.
Set them under **Settings → Variables**, or with `GET`, `POST`, `PUT` and `DELETE` on
`/api/v1/variables`. A run reads them once, when it starts. A variable that was never set is
`undefined`.

- A key starts with a letter or `_`, and holds letters, digits and `_`, at most 64 characters.
- A variable can have a second value for [staging](/concepts/api-endpoints/#staging), `stagingValue` in
  the API. Runs there read it instead, and so do the workflows they call.
- A value has at most 4096 bytes. A tenant has at most 500 variables.
- Values are plain text that everybody in the tenant can read. Put secrets in a credential.
- A scoped key needs `workflow:read` to list them and `workflow:write` to change them. Embed sessions
  and keys bound to one workflow are refused.

## Checked before a run

The editor marks an unclosed `{{`, text that is not a JavaScript expression, an unknown `$name` and an
unknown node name. `kilasflow workflow validate` (`POST /workflows/validate`) reports expressions that
do not parse, unknown functions, unknown node names, and names that never have a value, such as
`{{ $foo.x }}`, `{{ foo }}` or `{{ $jmespath($json, 'a') }}`. A name like that in a part only some items
reach, such as `{{ $json.a || foo }}`, is a warning, and the workflow stays valid. So is `{{ $json.a }}`
saved as plain text, without the expression mark: it is never evaluated.

Neither stops you from saving, activating or running. A mistake fails the node when a run reaches it:

```
execute node "Missing node": parameter "Fields to set → x": $('Nope'): no node named "Nope" in this workflow
```

To try an expression on real data, evaluate it in a run that has happened:

```
POST /api/v1/executions/{id}/eval
{"expression": "{{ $json.email }}", "nodeId": "…"}
```

The answer has the `value` and its `type`. `run` and `item` pick which input it reads. Nothing runs and
nothing is stored. The CLI has it as [`kilasflow debug eval`](/reference/cli/).

## Functions

### Text

`toUpperCase`, `toLowerCase`, `trim`, `trimStart`, `trimEnd`, `split`, `replace`, `replaceAll`,
`startsWith`, `endsWith`, `includes`, `indexOf`, `lastIndexOf`, `slice`, `substring`, `charAt`, `at`,
`padStart`, `padEnd`, `repeat`, `match`, `matchAll`, `search`, `concat`, `substr`, `charCodeAt`, `codePointAt`,
`toLocaleUpperCase`, `toLocaleLowerCase`, `urlEncode`, `urlDecode`, `base64Encode`, `base64Decode`, `hash`,
`parseJson`, `removeTags`, `quote`.

- `replace` changes the **first** match, and `replaceAll` every one. With a
  [regular expression](#regular-expressions), the flag `g` decides.
- `matchAll` gives its matches inside `[...]` or `Array.from()`.
- `match` also takes a text, which it reads as a pattern in [Go's syntax](https://pkg.go.dev/regexp/syntax).
- `hash()` is MD5. `hash('sha256')` and `sha1`, `sha224`, `sha384` and `sha512` are the others.
- `.length` has no parentheses. It counts an emoji once.

### Lists

`join`, `includes`, `indexOf`, `lastIndexOf`, `slice`, `concat`, `sort`, `map`, `filter`, `find`,
`findIndex`, `some`, `every`, `reduce`, `flat`, `flatMap`, `reverse`, `first`, `last`, `all`, `sum`,
`count`, `removeDuplicates`, `unique`, `toSorted`, `toReversed`, `fill`, `chunk`, `compact`, `randomItem`, `pop`,
`shift`.

- `includes` compares type and value, so `[1, 2].includes('2')` is `false`.
- `sort()` compares as text and gives `[1, 10, 9]`. For numbers use `sort((a, b) => a - b)`. The list
  itself does not change.
- `join()` puts `,` between the entries.
- `chunk(2)` cuts a list into lists of two. `compact()` drops empty entries.
- `pop()` and `shift()` give the last and the first entry of a list made in the expression, as in
  `$json.path.split('/').pop()`. For a list of the item use `.at(-1)` and `.at(0)`.
- `.length` has no parentheses, and `count()` gives the same number.

### Objects and numbers

- Objects: `keys`, `values`, `hasField`, `hasOwnProperty` and `removeField`. `removeField` gives a copy.
- Numbers: `toFixed`, `toLocaleString`, `abs`, `ceil`, `floor`, `round`, `isEven` and `isOdd`.
  `(2.567).round(1)` is `2.6`.

`toLocaleString()` writes `1,234.5`. It takes `minimumFractionDigits`, `maximumFractionDigits`, `useGrouping`,
`style: 'percent'` and `style: 'currency'` with `USD`, `EUR` or `GBP`. American English is the only language for
numbers.

### Any value

`toString`, `toNumber`, `toBoolean`, `toJsonString`, `toDateTime`, `isEmpty`, `isNotEmpty`, `isNumeric`,
`extractEmail`, `extractDomain`, `extractUrl`, `extractNumber`.

`toBoolean` reads the texts `false`, `no`, `0` and an empty one as `false`, and any other text as `true`.

In text, an object appears as JSON and a list as its entries with commas. Count an object's fields with
`Object.keys($json.rows).length`.

### Namespaces

| Namespace | Members |
| --- | --- |
| `JSON` | `stringify`, `parse` |
| `Object` | `keys`, `values`, `entries`, `fromEntries`, `assign` into a new object: `Object.assign({}, $json, { sent: true })` |
| `Array` | `isArray`, `from` |
| `Math` | `abs`, `ceil`, `floor`, `round`, `trunc`, `sqrt`, `cbrt`, `sign`, `log`, `log2`, `log10`, `exp`, `sin`, `cos`, `tan`, `pow`, `hypot`, `min`, `max`, `random`, plus `Math.PI` and `Math.E` |
| `Number` | `isInteger`, `isFinite`, `isNaN`, `parseInt`, `parseFloat` |
| `String` | `fromCharCode` |
| `Date` | `now`, `parse`, `UTC` |
| `DateTime` | `now`, `local`, `utc`, `fromISO`, `fromMillis`, `fromSeconds`, `fromFormat`, `fromJSDate`, and layouts for `toLocaleString`: `DATE_SHORT`, `DATE_MED`, `DATE_FULL`, `DATE_HUGE`, `DATETIME_SHORT`, `DATETIME_MED`, `TIME_SIMPLE` |

`parseInt`, `parseFloat`, `Number`, `String`, `Boolean`, `isNaN`, `encodeURIComponent`, `encodeURI`,
`decodeURIComponent` and `decodeURI` work as in JavaScript. A list method takes them, and the members
above, by name: `.map(String)`, `.filter(Boolean)`, `.map(Math.round)`. It does not take `Math.min`,
`Math.max` and `Math.hypot`, which would read the index and the list as well. As in JavaScript,
`.map(parseInt)` reads the index as the radix, so write `.map(x => parseInt(x))`.

### Dates

These work on `$now`, `$today` and every other date:

| Call | What it gives |
| --- | --- |
| `format(pattern)`, `toFormat(pattern)` | Text, with the [tokens](#format-tokens) below |
| `setLocale('id')`, `toFormat(pattern, {locale: 'id'})` | The names of months and weekdays in Indonesian: `Senin, 3 Agustus 2026` for `cccc, d MMMM yyyy`. Besides `en` there is no other language, and a Code node has no Indonesian. |
| `plus({days: 1})`, `plus(1, 'day')`, `minus(…)` | A later or earlier date |
| `plusDays(n)`, `minusDays(n)` | The same in days |
| `startOf(unit)`, `endOf(unit)` | The start or end of a unit. A week starts on Monday. |
| `diff(other, unit)` | A number, in milliseconds without a unit. `diff(other, 'days').days` is the same number. |
| `diff(other, ['months', 'days'])` | The difference spread over these units, as `{ months: 1, days: 3 }` |
| `setZone(zone)`, `toUTC()` | The same moment in an IANA zone or in UTC. An unknown zone is an error. `setZone(zone, {keepLocalTime: true})` keeps the clock and moves the moment. |
| `toISO()`, `toJSON()` | `2026-09-19T15:36:41.792+07:00` |
| `toISOString()` | The same in UTC, with `Z` |
| `toISODate()`, `toISOTime()` | `2026-09-19`, `15:36:41.792+07:00` |
| `toMillis()`, `valueOf()`, `toSeconds()`, `toUnixInteger()` | Time since 1970 |
| `toObject()` | The parts as an object |
| `toJSDate()` | The date itself |
| `isValid()` | `true` or `false` |
| `isWeekend()` | `true` on Saturday and Sunday |
| `toLocaleString(options)` | `9/19/2026`, or what the options or a layout such as `DateTime.DATE_MED` ask for |

Read parts without parentheses: `.year`, `.month`, `.day`, `.hour`, `.minute`, `.second`,
`.millisecond`, `.weekday` (Monday is 1), `.zoneName`, `.offset` (minutes), `.isValid`, `.quarter`,
`.weekNumber`, `.weekYear`, `.ordinal` (the day of the year), `.daysInMonth`, `.daysInYear`, `.isInLeapYear`,
`.monthLong`, `.monthShort`, `.weekdayLong`, `.weekdayShort` and `.ts` (milliseconds since 1970).

Compare two dates with `<`, `>`, `<=`, `>=` and `==`. `$now - $today` gives milliseconds. In the
JavaScript Code node, `==` between two dates is always `false`.

```
{{ $now.year }}
{{ $today.plus({days: 14}).toISODate() }}
{{ DateTime.fromMillis($json.ts).toFormat('d. MMM. y') }}
```

**Text is not a date.** Convert it first: `{{ $now > $json.due.toDateTime() }}`. `toDateTime()` and
`fromISO()` read ISO 8601, such as `2026-12-31` or `2026-12-31T09:00:00+07:00`. Without an offset, the
text is read in the workflow's time zone. `DateTime.fromFormat(text, pattern)` reads text that is not ISO.
The date conditions of If, Filter and Switch read text the same way, with no need to convert it.

**A date is in the workflow's time zone** when `DateTime` makes it with `fromISO`, `fromMillis`,
`fromSeconds`, `fromFormat` or `fromJSDate`. `DateTime.fromMillis($json.ts).hour` is the hour there. End the
call with `{zone: 'Asia/Tokyo'}` for another zone, or with `{setZone: true}` to keep the offset of the text.
`toDateTime()` without a format keeps the offset of its text.

`toDateTime(format)` also gives a date in the workflow's time zone. It takes the format of what it
reads: `'ms'`, `'s'`, `'us'` or `'excel'` for a number, and the tokens below for text. `{{ $json.created.toDateTime('s') }}` reads Unix seconds.

The clock follows the workflow's `settings.timezone`, or else
[`execution.default_timezone`](/operate/configuration-reference/#executiondefault_timezone). A zone the
server does not know counts as UTC.

#### JavaScript's Date

`new Date()`, `new Date(text)`, `new Date(milliseconds)` and `new Date(2026, 0, 31)` make JavaScript's own date.
It has `getFullYear`, `getMonth` (January is 0), `getDate`, `getDay`, `getHours`, `getMinutes`, `getSeconds`,
`getMilliseconds`, `getTime` and `getTimezoneOffset`, the same with `UTC`, such as `getUTCDate`, and the `set…` of each.
`toISOString`, `toJSON`, `toUTCString`, `toDateString`, `toLocaleDateString`, `toLocaleTimeString`, `toLocaleString`
and `format` write it.

```
{{ new Date($json.created).toISOString() }}
{{ new Date(Date.now() - 86400000).toLocaleDateString('en-US', { month: 'long', day: 'numeric' }) }}
```

- Days and hours are those of the workflow's time zone, as with `$now`.
- It reads ISO 8601 and texts such as `Mar 5, 2026 10:20`, `3/5/2026` (the month first) and
  `Thu, 05 Mar 2026 10:20:30 GMT`. Any other text is an error: read it with `DateTime.fromFormat`.
- `toLocaleString` and its two siblings write `en-US`, the usual dates in `en-GB`, and plain dates in `en-CA` and
  `sv-SE`. For Indonesian, write `.toDateTime().toFormat('d MMMM yyyy', {locale: 'id'})`.
- In text, say how it is written. `{{ new Date() }}` on its own is `2026-03-05T10:20:30.000Z`.
- Mapped to a `DATE` column of a PostgreSQL or MySQL step, it is the day in the workflow's time zone. Out of
  another step, such as Edit Fields, it is text in UTC, and that is the day before until 07:00 in Jakarta. Write
  `{{ $now.toISODate() }}` there.
- In an *Execute query* of MySQL or MariaDB, dates are sent in UTC. To compare with a `DATE` column, write
  `{{ $today.toISODate() }}`. MariaDB refuses a text with an offset, such as `{{ $now.toISO() }}`.
- `plus`, `minus`, `.year` and the rest belong to `$now` and `DateTime`: add `.toDateTime()` first.

#### Format tokens

The tokens follow Luxon, here and in the [Date & Time](/reference/nodes/date-time/) node:

| Token | Renders |
| --- | --- |
| `y`, `yy`, `yyyy` | the year as written, two-digit, four-digit |
| `M`, `MM`, `MMM`, `MMMM` | the month as a number, padded, short name, full name |
| `L`, `LL`, `LLL`, `LLLL` | the same |
| `d`, `dd` | the day of the month |
| `E`/`c`, `EEE`/`ccc`, `EEEE`/`cccc` | the weekday as a number (Monday is 1), short name, full name |
| `H`, `HH`, `h`, `hh` | the hour, 24-hour or 12-hour |
| `m`, `mm`, `s`, `ss` | minutes and seconds |
| `S`, `SSS` | milliseconds, as a number or padded to three digits |
| `a` | `AM` or `PM` |
| `Z`, `ZZ`, `ZZZ` | the offset: `+7`, `+07:00`, `+0700` |
| `z`, `ZZZZ` | the zone, `Asia/Jakarta`, and its short name in American English: `EST`, or `GMT+7` where it has none |
| `q`, `qq`, `o`, `ooo` | the quarter, padded, the day of the year, padded |
| `W`, `WW`, `kkkk` | the ISO week, padded, and the year it belongs to |
| `X`, `x` | Unix seconds, milliseconds |
| `D`, `DD`, `DDD`, `DDDD` | `9/19/2026`, `Sep 19, 2026`, `September 19, 2026`, `Saturday, September 19, 2026` |
| `t`, `tt`, `ttt` | `3:36 PM`, `3:36:41 PM`, `3:36:41 PM GMT+7` |
| `T`, `TT`, `TTT` | `15:36`, `15:36:41`, `15:36:41 GMT+7` |
| `f`, `ff`, `fff` | `D`, `DD` or `DDD` with the time: `9/19/2026, 3:36 PM` |
| `F`, `FF`, `FFF` | the same with seconds |
| `u`, `uu`, `uuu` | the fraction of the second: `041`, `04`, `0` |
| `G`, `GG`, `yyyyyy`, `kk` | `AD`, `Anno Domini`, the year padded to six digits, the ISO week's year in two |
| `MMMMM`, `EEEEE` | the first letter of the month and of the weekday |

Text inside `'…'` or `[…]` stays as it is. In the Date & Time node, only `'…'` does. A token that is
not in this table is printed as you wrote it.

`DateTime.fromFormat(text, pattern)` reads only `y yy yyyy M MM MMM MMMM d dd H HH h hh m mm s ss S SSS a
Z ZZ ZZZ`. It fails on any other, and names the pattern. A larger unit that is not in the pattern is
today's, so `HH:mm` is a time today.

## Missing values

A path that does not exist gives `null` on its own and nothing inside text. So does a field that is
`null`, except outside quotes in a text that is JSON. A method on it fails with
`cannot read trim() of undefined`. [Missing values](/concepts/expressions/#missing-values) shows how to
write around that.
