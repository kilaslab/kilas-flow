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

- **Values**: numbers, `'…'`, `"…"`, `` `…${…}…` ``, `true`, `false`, `null`, `undefined`, lists and
  objects
- **Access**: `.field`, `["key"]`, `[0]`, `?.field`, `?.[0]`, `?.()`
- **Operators**: `+ - * / %`, `!`, `=== !== == != < <= > >=`, `&&`, `||`, `??`, `? :` and parentheses
- **Calls**: `name(args)`, methods, and `...spread` between the arguments
- **Arrow functions** inside `map`, `filter`, `find`, `findIndex`, `some`, `every`, `reduce` and
  `flatMap`

```
{{ $json.items.filter(i => i.price > 10).map(i => i.name) }}
{{ $json.total / 100 }}
{{ $json.nickname ?? $json.name }}
{{ `Order ${$json.id} shipped` }}
```

These fail the node: assignment (`=`, `+=`, `++`), the comma operator, `;`, comments, regular
expressions, `let`, `const`, `var`, `function`, `class`, `new`, `import`, `typeof`, `instanceof`,
`this`, and any name that is not on this page. A function that does not exist fails the node even in a
branch of `? :` that is not taken.

### Limits

| Limit | Value |
| --- | --- |
| Length of one expression | 128 KiB |
| Nesting | 1,000 levels |
| Work in one evaluation | 10 million steps |
| Texts, lists and objects it makes and still holds | 128 MiB |
| The value it hands back | 256 MiB |
| Arrow functions that call each other | 10,000 operations deep |
| Depth of a value written as text or handed back | 10,000 levels |
| Text that `repeat`, `padStart` and `padEnd` build | 16 MiB |
| Pattern of `match` | 64 KiB, or 100,000 parts with every `{n}` written out |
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
- A value has at most 4096 bytes. A tenant has at most 500 variables.
- Values are plain text that everybody in the tenant can read. Put secrets in a credential.
- A scoped key needs `workflow:read` to list them and `workflow:write` to change them. Embed sessions
  and keys bound to one workflow are refused.

## Checked before a run

The editor marks an unclosed `{{`, text that is not a JavaScript expression, an unknown `$name` and an
unknown node name. `kilasflow workflow validate` (`POST /workflows/validate`) reports expressions that
do not parse, unknown functions, unknown node names, and names that never have a value, such as
`{{ $foo.x }}`, `{{ foo }}` or `{{ $jmespath($json, 'a') }}`. A name like that in a part only some items
reach, such as `{{ $json.a || foo }}`, is a warning, and the workflow stays valid.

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
`padStart`, `padEnd`, `repeat`, `match`, `concat`.

- `replace` changes the **first** match, and `replaceAll` every one.
- `.length` has no parentheses. It counts an emoji once.

### Lists

`join`, `includes`, `indexOf`, `lastIndexOf`, `slice`, `concat`, `sort`, `map`, `filter`, `find`,
`findIndex`, `some`, `every`, `reduce`, `flat`, `flatMap`, `reverse`, `first`, `last`, `all`, `sum`,
`count`, `removeDuplicates`, `unique`.

- `includes` compares type and value, so `[1, 2].includes('2')` is `false`.
- `sort()` compares as text and gives `[1, 10, 9]`. For numbers use `sort((a, b) => a - b)`. The list
  itself does not change.
- `join()` puts `,` between the entries.
- `.length` has no parentheses, and `count()` gives the same number.

### Any value

`toString`, `toNumber`, `toBoolean`, `toJsonString`, `toDateTime`, `isEmpty`, `isNumeric`,
`extractEmail`, `extractDomain`, `extractUrl`, `extractNumber`. Numbers also have `toFixed`.

`toBoolean` reads the texts `false`, `no`, `0` and an empty one as `false`, and any other text as `true`.

In text, an object appears as JSON and a list as its entries with commas. Count an object's fields with
`Object.keys($json.rows).length`.

### Namespaces

| Namespace | Members |
| --- | --- |
| `JSON` | `stringify`, `parse` |
| `Object` | `keys`, `values`, `entries`, `fromEntries` |
| `Array` | `isArray`, `from` |
| `Math` | `abs`, `ceil`, `floor`, `round`, `trunc`, `sqrt`, `cbrt`, `sign`, `log`, `log2`, `log10`, `exp`, `sin`, `cos`, `tan`, `pow`, `hypot`, `min`, `max`, plus `Math.PI` and `Math.E` |
| `Number` | `isInteger`, `isFinite`, `parseInt`, `parseFloat` |
| `DateTime` | `now`, `local`, `utc`, `fromISO`, `fromMillis`, `fromSeconds`, `fromFormat`, `fromJSDate` |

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
| `plus({days: 1})`, `plus(1, 'day')`, `minus(…)` | A later or earlier date |
| `plusDays(n)`, `minusDays(n)` | The same in days |
| `startOf(unit)`, `endOf(unit)` | The start or end of a unit. A week starts on Monday. |
| `diff(other, unit)` | A number, in milliseconds without a unit. `diff(other, 'days').days` is the same number. |
| `diff(other, ['months', 'days'])` | The difference spread over these units, as `{ months: 1, days: 3 }` |
| `setZone(zone)`, `toUTC()` | The same moment in an IANA zone or in UTC. An unknown zone is an error. |
| `toISO()`, `toJSON()` | `2026-09-19T15:36:41.792+07:00` |
| `toISOString()` | The same in UTC, with `Z` |
| `toISODate()`, `toISOTime()` | `2026-09-19`, `15:36:41.792+07:00` |
| `toMillis()`, `valueOf()`, `toSeconds()`, `toUnixInteger()` | Time since 1970 |
| `toObject()` | The parts as an object |
| `toJSDate()` | The date itself |
| `isValid()` | `true` or `false` |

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

A path that does not exist gives `null` on its own and nothing inside text. A method on it fails with
`cannot read trim() of undefined`. [Missing values](/concepts/expressions/#missing-values) shows how to
write around that.
