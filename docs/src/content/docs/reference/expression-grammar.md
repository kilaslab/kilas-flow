---
title: Expression grammar
description: Every root and every function an expression may use, with what each one takes and returns.
sidebar:
  order: 4
---

The complete grammar. For *why* it is shaped this way — the two dialects, the
closed allowlist, the narrowed `$env` — see
[expressions](/concepts/expressions/).

A running server publishes its own list at
`GET /api/v1/expression-grammar`, generated from the evaluator itself, so the
editor validates against the server rather than a copy that drifts from it. That
endpoint is authoritative for the instance you are talking to, and it is the
exhaustive list. This page describes the shape of each group, the behaviours that
surprise an author arriving from n8n, and the limits.

## Marking an expression

A parameter is evaluated only when it carries the explicit marker:

```json
{ "mode": "expression", "value": "{{ $json.email }}" }
```

A fixed string containing `{{ }}` is still data. An imported n8n workflow uses
the other dialect — a leading `=` on a plain string — and the importer translates
between the two, so the `=` form never reaches the evaluator.

Resolution walks the whole parameter tree, so the marker may appear at any depth
inside a nested object or list.

## Syntax

A body is a JavaScript expression, not a path. Everything below parses and
evaluates:

- **literals** — numbers, `'…'`, `"…"`, `` `…${…}…` ``, `true`, `false`, `null`,
  `undefined`, array literals and object literals
- **access** — `.field`, `["key"]`, `[0]`, and the optional forms `?.field`,
  `?.[0]`, `?.()`
- **operators** — `+ - * / %`, unary `! - +`, `=== !== == != < <= > >=`, `&&`,
  `||`, `??`, the ternary `? :`, and parentheses
- **calls** — `name(args)`, method calls, expression arguments, and `...spread`
  in an argument list
- **arrow functions** — `t => …`, `(a, b) => …`, `() => …`, usable as the
  argument to `map`, `filter`, `find`, `findIndex`, `some`, `every`, `reduce` and
  `flatMap`

This is the expression subset n8n workflows actually use, and a grammar that
understood only a root followed by field reads refused most of it:

```
{{ $json.items.filter(i => i.price > 10).map(i => i.name) }}
{{ $json.total / 100 }}
{{ $json.nickname ?? $json.name }}
{{ `Order ${$json.id} shipped` }}
```

Refused before anything is evaluated. The editor marks these and [`workflow
validate`](#checked-before-a-run) reports them; saving and activating do not
refuse them, so a run that reaches the node fails there:

- assignment (`=`, `+=`, `++`), and the comma operator
- `;`
- declarations (`let`, `const`, `var`), `function`, `class`, `new`, `import`,
  `typeof`, `instanceof`
- a call to a name that is not on the served list. `exec`, `eval`, `require` and
  `constructor` are not blocked by a denylist — they are simply not names this
  grammar has

A root that is not in the table below (`$foo`), and a bare identifier that is
neither an arrow parameter nor a namespace (`JSON`, `Object`, `Array`, `Math`,
`Number`, `String`, `Boolean`, `DateTime`), parse and then fail the run. The
editor marks the unknown root; `workflow validate` reports neither.

There are no comments, and a comma is only legal inside an argument list, an
array or an object.

Nothing here is statement-level. There is no assignment, no declaration and no
import, so a body has nothing to do except read data and transform it — which is
the property the whole design is built around, and widening the syntax did not
weaken it.

## Roots

These are the names that read from the run. Any other `$name` fails the
expression.

| Root | Yields |
| --- | --- |
| `$json` | the current item's fields |
| `$input` | the n8n input API, and the port map underneath it (see below) |
| `$node["Name"]` | the named node's output (see below) |
| `$('Name')` | the named node, as a receiver for `.item`, `.first()`, `.last()`, `.all()`, `.params` — the item methods take an optional `(branch, run)` |
| `$items('Name', output?, run?)` | that node's items on one output as a list, output 0 unless `output` names another (an IF's `false` branch is 1); `$items()` is this node's own input items. Only the node's latest run is kept: `run` may name it by its number (`$runIndex` in a loop that runs in step) or as `-1`, and an earlier run is an error rather than the latest run's items |
| `$env` | the allowlisted environment (see below) |
| `$execution` | `.id`, `.mode`, `.test` (true for a [test run](/guides/test-runs/)), `.resumeUrl`, `.approvalUrl` and `.resumeFormUrl` |
| `$workflow` | `.id`, `.name` and `.active` |
| `$itemIndex` | the current item's position, as a number |
| `$runIndex` | the current run of this node, as a number |
| `$vars` | the tenant's variables, as an object of strings |
| `$now` | the current instant, as a date |
| `$today` | the start of today, as a date |
| `$fromAI('name')` | a parameter an AI agent fills in |
| `$tool.name`, `$tool.parameters` | the tool an agent wants to use and what it wants to give it; an error outside a [Human Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs) |

`$now` and `$today` are fixed for the whole evaluation of one parameter tree, so
two expressions in the same node cannot disagree about the time.

`$fromAI` is an error anywhere other than a parameter an AI agent fills. There it
evaluates to the model's argument — or the call's default, in its declared type
— as a value, never as expression source, so an argument that spells an
expression stays text. `$fromai` and `$fromAi` are accepted spellings.

### Variables

`$vars` holds the tenant's variables, n8n's Settings → Variables: key/value
pairs every workflow of the tenant reads as `{{ $vars.API_BASE }}`. They are
managed under **Settings → Variables** in the dashboard or through the API
(`GET /api/v1/variables`, `POST /api/v1/variables`, `PUT` and `DELETE
/api/v1/variables/{id}`). A run reads them once, when it starts, so an edit
reaches the next run and never changes one already in flight. A variable that
was never set stays absent (`undefined`) rather than being invented.

- A key starts with a letter or underscore and holds only letters, digits and
  underscores (at most 64 characters), so every key reads as `$vars.KEY`. A
  value is text of at most 4096 bytes, and a tenant holds at most 500.
- Values are stored and listed as plain text, as in n8n. A secret belongs in a
  credential, never in a variable.
- The endpoints take a tenant-wide key, or a scoped key with `workflow:read` to
  list and `workflow:write` to change. An embed session and a key bound to one
  workflow are refused, because every workflow of the tenant reads the same
  set.
- The Code node's `$vars` is the same object.

`$input` answers both shapes an author may have written. `$input.item`,
`$input.first()`, `$input.last()`, `$input.all()` and `$input.isExecuted` are the
n8n API; `$input.main[0].field` and `$input.main[0].json.field` read the port map
by name. `$input.params` is undefined, as it is in n8n. When there is no `main`
port, the n8n accessors read the first port in name order.

### Node accessors

| Form | Yields |
| --- | --- |
| `$node["Name"].json.field` | a field of the corresponding item |
| `$node["Name"].field` | the same value, unwrapped |
| `$('Name').item` | the item this one descends from, or a refusal |
| `$('Name').first(branch?, run?)` | its first item on the output this node is connected to |
| `$('Name').last(branch?, run?)` | its last item on the output this node is connected to |
| `$('Name').all(branch?, run?)` | all of its items on the output this node is connected to (found upstream through any nodes in between, as n8n finds it; the first output when this node is not connected to it) |
| `$('Name').params` | that node's own resolved configuration |
| `$('Name').isExecuted` | boolean |

`branch` and `run` name another output and run of the node, as n8n and the
Code node take them: `.all(1)` reads an IF's `false` branch from anywhere,
`.first(0, -1)` the first item of its `true` branch in the latest run. The run
may be the node's latest by its number (`$runIndex` in a loop that runs in
step) or as `-1`; an earlier run is an error rather than the latest run's
items, and an output the node does not have is an error naming it — the same
reads and the same refusals as `$items('Name', output, run)`. Without `branch`
the connected output is read, and on a plain list — `$json.tags.first()` —
these methods take no arguments at all.

`$node["Name"].json` is the item that **corresponds to the current one**: the
paired item when the runtime established lineage, and otherwise the item at the
same position. It is not the first item. That fallback is correct only when the
source node produced exactly one item, and silently repeats the first row of a
multi-item flow — a Split Out followed by `$node["Split Out"].json.v` returned
the first value three times instead of a, b, c.

`.item` is checked against [paired-item lineage](/concepts/items-and-lineage/)
and gives you the paired item or nothing. It follows the item back hop by hop
through the nodes that handed it on, so it resolves exactly after IF, Set,
Filter, Merge and loops; when the runtime could not establish the
correspondence it **fails with the reason** — an item combined from several of
the node's items, one from an earlier run of a node in a loop, or a node that
changed the item count without recording how — rather than falling back to the
first item. To reach one of several,
use `.all()`, `.first()` or `.last()`.

`$('Name')` and `$items('Name')` naming a node that has not produced output in
this run are an **error**, not an absent value: a node that never ran cannot be
what the author meant. The error says which of two mistakes it is, because they
are fixed in different places:

```
$('Nope'): no node named "Nope" in this workflow
$('Yes'): node "Yes" did not run before this one in this execution, so it has no output to read
```

The first is a typo, or a node renamed or deleted since, and is fixed in the
expression. The second names a node on a branch this run did not take, or one
that runs after the reader, and is fixed in the graph. `$node["Name"]` behaves
the other way — it is an ordinary field read on a map, so an unknown name
resolves to undefined and yields `null`.

A failed expression names the field it sits in the way the editor labels it,
and the node once:

```
execute node "Missing node": parameter "Fields to Set → x": $('Nope'): no node named "Nope" in this workflow
```

A row of a Set node, a key/value pair or a fixed collection is named by the
name it carries, and a row without one by its position (`row 2`).

### Checked before a run

`kilasflow workflow validate` (`POST /workflows/validate`) reads every
expression without running it and reports, as a blocking diagnostic at the
node and the field, a template that does not parse — the same message the run
would fail with — and a `$('Name')`, `$items('Name')`, `$node["Name"]` or
`$node.Name` naming a node the workflow does not have. A name that exists is
not reported even when the node is not upstream of the reader: whether it ran
is the run's to say. Neither check gates activation or a run, so a workflow
that reads a deleted node on a rarely-taken branch keeps running until that
branch is taken. The editor marks the node on the canvas for an unclosed
`{{`, a body that is not a JavaScript expression (`{{ $json.path + }}`), an
unknown root and an unknown node name. The parser here reads a subset of
JavaScript, so what JavaScript allows and the subset refuses — assignment, a
regular expression, a comment, `typeof` — is left to `workflow validate`, and
so is a form only this parser reads, such as `$json.items.0`.

To try one against real data, evaluate it in a run that has happened:
`POST /api/v1/executions/{id}/eval` with `{"expression": "{{ $json.email }}",
"nodeId": "…"}` answers the `value` and its `type`, reading `$json` as that node
received it (`run` and `item` pick which). Nothing runs and nothing is stored.
The preview under an expression field uses it, and the CLI has it as
[`kilasflow debug eval`](/reference/cli/).

### `$env`

`$env.KEY` reads only process environment variables named
`KILASFLOW_WORKFLOW_ENV_KEY` — the prefix is required when setting the variable
and stripped when reading it. Nothing else in the process environment is
reachable.

The whole map is readable — `Object.keys($env)` lists what did reach the
workflow — but a key that is **not** there is a loud error rather than an empty
string:

```
$env.FOO is not set; only variables exported as KILASFLOW_WORKFLOW_ENV_FOO reach a workflow
```

That is deliberate. A missing credential that resolved to `""` sent a request to
an empty base URL and looked like an upstream failure; naming the allowlist turns
a typo into a message the author can act on.

### Roots you cannot use

`$parameter`, `$value` and `$credentials` exist for the declarative routing
interpreter only. They are refused in any user-authored expression, and are
absent from the list this endpoint serves, so the editor never offers them.

## Functions

Calls resolve at parse time, so a call to a name that is not on the list fails
the whole expression, also when it sits in a branch that is not taken.
`GET /api/v1/expression-grammar` is the exhaustive list; what follows is the
grouping, and the parts of each group that differ from the JavaScript an author
already knows.

### Strings

`toUpperCase`, `toLowerCase`, `trim`, `trimStart`, `trimEnd`, `split`, `replace`,
`replaceAll`, `startsWith`, `endsWith`, `includes`, `indexOf`, `lastIndexOf`,
`slice`, `substring`, `charAt`, `at`, `padStart`, `padEnd`, `repeat`, `match`,
`concat`.

| Call | Note |
| --- | --- |
| `replace(old, new)` | replaces the **first** occurrence, as JavaScript does |
| `replaceAll(old, new)` | replaces every one |
| `.length` | a **property**, not a call: `str.length` works and `str.length()` is refused, exactly as n8n refuses it |
| `includes(text)` | substring test |

`.length` counts runes, so a non-Latin character or an emoji counts once.

### Lists

`join`, `includes`, `indexOf`, `lastIndexOf`, `slice`, `concat`, `sort`, `map`,
`filter`, `find`, `findIndex`, `some`, `every`, `reduce`, `flat`, `flatMap`,
`reverse`, `first`, `last`, `all`, `sum`, `count`, `removeDuplicates`, `unique`.

`map`, `filter`, `find`, `findIndex`, `some`, `every`, `reduce` and `flatMap`
take an arrow function; `reduce` may also take a seed.

| Call | Note |
| --- | --- |
| `join(separator)` | `join()` with no argument joins with `,` |
| `includes(value)` | **SameValueZero**, not a stringified comparison |
| `.length` | a property, not a call |
| `count()` | the number of entries |
| `unique()`, `removeDuplicates()` | the list without repeats |
| `sort()` | JavaScript's default string ordering (`[1, 10, 9]`), returned as a copy; `sort((a, b) => a - b)` orders numbers |

The `includes` comparison is the trap that bites hardest coming from n8n,
because both answers look equally plausible:

```
{{ [3,1,2,2].includes(2) }}     →  true
{{ [3,1,2,2].includes('2') }}   →  false
```

Comparing entries as text made both of those the opposite of n8n's answer.

`first()`, `last()` and `all()` accept a plain list, a node or an input source, so
`$json.tags.first()` and `$('Name').first()` are the same function.

### Any value, objects and numbers

Any value carries `toString`, `toNumber`, `toBoolean`, `toJsonString`,
`toDateTime`, `isEmpty`, `isNumeric`, and the extractors `extractEmail`,
`extractDomain`, `extractUrl` and `extractNumber`. Numbers add `toFixed`.

`toJsonString()` renders a value as JSON. An object or list interpolated into
text already renders as JSON, rather than Go's `map[k:v]`; a list joins with
commas.

`.length` is defined on strings and lists, not on objects, so an object is
counted through its keys: `Object.keys($json.rows).length`.

### Namespaces

Namespace objects carry the names a JavaScript author expects to find.

| Namespace | Members |
| --- | --- |
| `JSON` | `stringify`, `parse` |
| `Object` | `keys`, `values`, `entries`, `fromEntries` |
| `Array` | `isArray`, `from` |
| `Math` | `abs`, `ceil`, `floor`, `round`, `trunc`, `sqrt`, `cbrt`, `sign`, `log`, `log2`, `log10`, `exp`, `sin`, `cos`, `tan`, `pow`, `hypot`, `min`, `max`, plus `Math.PI` and `Math.E` |
| `Number` | `isInteger`, `isFinite`, `parseInt`, `parseFloat` |
| `DateTime` | `now`, `local`, `utc`, `fromISO`, `fromMillis`, `fromSeconds`, `fromFormat`, `fromJSDate` |

`parseInt`, `parseFloat`, `Number`, `String`, `Boolean`, `isNaN`,
`encodeURIComponent`, `encodeURI`, `decodeURIComponent` and `decodeURI` are also
plain global calls, as they are in JavaScript.

`$jmespath()` exists as a name and refuses with a message: it is not implemented,
and a refusal is better than a plausible wrong answer.

### Dates

A date receiver is `$now`, `$today`, or the result of another date function.

| Call | Arguments | Returns |
| --- | --- | --- |
| `format(pattern)`, `toFormat(pattern)` | 1 | a string, using the tokens below |
| `plus(duration)`, `minus(duration)` | 1–2 | a date — a duration object (`{days: 1}`) or a number with a unit (`plus(1, 'day')`) |
| `plusDays(n)`, `minusDays(n)` | 1 | a date; the same idea spelled the older way |
| `startOf(unit)`, `endOf(unit)` | 0–1 | a date; defaults to the millisecond, and weeks start on Monday as Luxon's do |
| `diff(other, unit)` | 1–2 | a number in the given unit, defaulting to milliseconds |
| `setZone(zone)` | 1–2 | the same instant in an IANA zone; an unknown zone is an error |
| `toISO()`, `toJSON()` | — | ISO 8601 with milliseconds and an offset |
| `toISODate()` | — | `2026-09-19` |
| `toISOTime()` | — | `15:36:41.792+07:00` |
| `toISOString()` | — | UTC with `Z` |
| `toMillis()`, `toSeconds()`, `valueOf()`, `toUnixInteger()` | — | epoch numbers |
| `toObject()` | — | the calendar fields as an object |
| `toJSDate()` | — | a `time.Time` |
| `toUTC()` | 0–2 | the same instant in UTC |
| `isValid()` | — | boolean |

The getters read like properties: `.year`, `.month`, `.day`, `.hour`, `.minute`,
`.second`, `.millisecond`, `.weekday` (Luxon numbering — Monday is 1, Sunday is
7), `.zoneName`, `.offset` (minutes) and `.isValid`.

`<`, `>`, `<=` and `>=` compare two dates by the moment they stand for, whatever
their zones, and `$now - $today` is a number of milliseconds. `==` and `===` ask
whether two dates are the same moment. In the JavaScript Code node two dates are
objects, so `==` is false there.

Text is not a date, not even ISO text. Convert it first:
`{{ $now > $json.due.toDateTime() }}`. `fromISO()` and
`toDateTime()` read ISO 8601: a day (`2026-12-31`), or a date and time with an
offset (`2026-12-31T09:00:00+07:00` or `…Z`) or without one
(`2026-12-31T09:00`). A day, or a time without an offset, is read in the
workflow's zone, so it is 09:00 there.

A date from `fromISO`, `fromMillis`, `fromSeconds`, `fromFormat` or
`fromJSDate` is in the workflow's zone, whatever offset the text had, so
`DateTime.fromMillis($json.ts).hour` is the hour there. `{zone: 'Asia/Tokyo'}`
as the last argument makes and reads it in another zone, and `{setZone: true}`
keeps the offset of the text. `toDateTime()` without a format keeps it too.

`toDateTime(format)` takes the format of its receiver: `'ms'`, `'s'`, `'us'` or
`'excel'` for a number, and the tokens below for text.
`{{ $json.created.toDateTime('s') }}` reads Unix seconds. The date is in the
workflow's zone, also when the text has an offset.

```
{{ $now.year }}
{{ $today.plus({days: 14}).toISODate() }}
{{ DateTime.fromMillis($json.ts).toFormat('d. MMM. y') }}
```

#### Format tokens

`format` and `toFormat` take **Luxon** tokens, not a Go reference-time layout,
because that is what the patterns in imported workflows already are. A pattern
such as `yyyy-MM-dd` is a calendar date, and `d. MMM. y` is a pattern that
appears in real imported workflows; both now produce what their author intended.

| Token | Renders |
| --- | --- |
| `y`, `yy`, `yyyy` | the year as written, two-digit, four-digit |
| `M`, `MM`, `MMM`, `MMMM` | the month as a number, padded, short name, full name |
| `L`, `LL`, `LLL`, `LLLL` | the same, standalone |
| `d`, `dd` | the day of the month |
| `E`/`c`, `EEE`/`ccc`, `EEEE`/`cccc` | the weekday as a number (Monday is 1), short name, full name |
| `H`, `HH`, `h`, `hh` | the hour, 24-hour or 12-hour |
| `m`, `mm`, `s`, `ss` | minutes and seconds |
| `S`, `SSS` | milliseconds, as a number or padded to three digits |
| `a` | `AM` or `PM` |
| `Z`, `ZZ`, `ZZZ`, `z` | the offset (`+7`, `+07:00`, `+0700`) or the zone name |
| `q`, `o`, `ooo` | the quarter, the day of the year, padded |
| `W`, `WW`, `kkkk` | the ISO week, padded, and the year it belongs to |
| `X`, `x` | Unix seconds, milliseconds |
| `D`, `DD`, `DDD`, `DDDD` | `9/19/2026`, `Sep 19, 2026`, `September 19, 2026`, `Saturday, September 19, 2026` |
| `t`, `tt`, `T`, `TT` | time presets |

Text inside `'…'` or `[…]` is literal, which is Luxon's own escaping. A token
outside this subset is emitted as written, so a pattern this runtime cannot read
is visible in the output rather than silently dropped.

`DateTime.fromFormat(text, pattern)` reads back a smaller subset — `y yy yyyy
M MM MMM MMMM d dd H HH h hh m mm s ss S SSS a Z ZZ ZZZ` — and fails naming the pattern
it could not read, rather than returning a plausible date. A larger unit that the
pattern leaves out is today's, so `HH:mm` is a time today.

#### Timezone, and how a date leaves an expression

`$now`, `$today` and `DateTime.local()` read the clock in the workflow's
`settings.timezone`, and in the server's
[`execution.default_timezone`](/operate/configuration-reference/#executiondefault_timezone)
when the workflow names none, which is UTC unless an operator set it. That is
what makes `$today` the local calendar day rather than midnight UTC. A zone that cannot be loaded falls back to
UTC rather than failing an execution that is already running.

A lone `{{ $now }}` is a `time.Time` — the value the Set, DateTime and IF nodes
already accept. In text, and inside an object or a list, the same instant renders
as ISO 8601 with milliseconds and an offset:

```
2026-09-19T15:36:41.792+07:00
```

## Absent values

A path that does not exist resolves to undefined, at any depth, and so does a
field read on text or a number:

```
{{ $json.missing }}           →  null
{{ $json.missing.deeper }}    →  null
name: {{ $json.missing }}!    →  "name: !"
```

An expression that is only the missing path yields null; one mixed with literal
text substitutes nothing. An object literal leaves an undefined member out, and
keeps a `null` you write.

Structural mistakes still fail loudly and say what they could not read: a method
called on a missing value (`cannot read trim() of undefined`; write `?.trim()`),
an unsupported root, a call to a function that is not on the served list, a call
with the wrong number of arguments, a syntax error, a read from a node that never
ran, or a read of a value whose lineage is unknown.

The split is intentional. A missing field is an ordinary condition in data that
came from somewhere else, and failing on it would make every optional field a
crash. A typo in a function name is a mistake in the workflow, and the only way
the author finds out is to hear about it.

## What the grammar still refuses

Statement-level syntax, and any access to the host. No assignment, no `;`, no
declaration, no `function`, no import, no `this`; every callable name comes from a
closed list and every root from the table above.

That is the sentence that makes "a tenant can write any expression they like"
safe: a node parameter is authored by whoever can edit a workflow, which in an
embedded multi-tenant deployment is a customer's end user. `require('fs')` is not
blocked by a denylist — it cannot be written, because an unknown callee never
resolves and nothing outside the closed lists has a name.

Control flow belongs to the `IF`, `Switch` and `Filter` nodes; shaping belongs to
the Set node's assignment collection; reaching the network or the filesystem
belongs to a node, which runs in the sandbox described under
[safety boundaries](/concepts/safety-boundaries/).

## Source

`internal/expression/roots.go` (`Roots`, and how `$node` and `$('Name')`
resolve), `internal/expression/methods.go` (`FunctionNames` and the receiver
methods), `internal/expression/globals.go` (namespaces, global functions and the
routing-only refusal), `internal/expression/parser.go` (the accepted syntax),
`internal/expression/evaluator.go` (evaluation, operators, `$env`),
`internal/expression/luxon.go` (the date format and parse tokens),
`internal/expression/expression.go` (`IsExpression`, `Resolve`),
`internal/expression/doc.go` (the rationale), `internal/api/handlers/nodes.go`
(the endpoint that serves this list).
