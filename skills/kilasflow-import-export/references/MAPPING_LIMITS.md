# Mapping and limits

The n8n boundary is a translation with a report, in both directions. This file
is what the reports mean, what maps, and what a report costs you. The mapping
table is not copied here: the advertised subset is what `supportedMappings[]`
returns from an export.

## The two report shapes

An **import** answers with the saved draft, `unsupported[]` and `webhooks[]`,
and the same report is stored with the revision it created. An **export**
answers with `format`, `workflow`, `lossy[]` and `supportedMappings[]`. The two
lists are the same vocabulary in opposite directions: `ImportIssue` and
`ExportIssue` mirror each other field for field, and an issue names the node
(`nodeName`, `nodeId`), the original n8n `type` and `typeVersion`, the specific
`field` where there is one, and a `reason` written as a sentence.

## The three severities

| Severity | Means | What to do |
| --- | --- | --- |
| `blocking` | the workflow cannot run as imported | fix it: the node is a placeholder, a Python Code node, JavaScript the runtime refuses, or a node whose `field` holds something it cannot use, often an expression |
| `lossy` | the element was carried, but differently | read it and decide; the workflow still activates |
| `dropped` | the element was not carried at all | decide whether you needed it — nothing about it survived |

`dropped` is deliberately not a soft `lossy`: saying a setting was carried in
some reduced form when it was ignored entirely would imply it was applied.

## What has no equivalent: node types

A node type outside the mapping list imports as `kilasflow.unsupported`. It is
designed behaviour, not a failure:

- the placeholder keeps the original `type`, the original `typeVersion` and a
  capsule holding the whole source node — its parameters, its credential
  reference, its notes, its retry policy;
- it renders where the original node was, so the graph keeps its shape;
- its validator always fails and compilation is what gates activation and
  running, so the draft saves, opens and can be edited and can never be
  activated or run until the node is replaced;
- it is registered at four arities — one, two, four and eight ports — and the
  import picks the smallest that covers the edges the source workflow drew,
  because the registry is keyed by type and version and one definition cannot
  have a variable port count.

The honest answer for most of these is an HTTP Request node against the same
API, since that is what the missing node was doing.

## The Code node: JavaScript runs, Python where it is on

The n8n Code node maps by its `language` parameter. Neither language is translated — a one-line
`items.map(…)` translates cleanly and the next body translates into something
that compiles and computes something else.

**JavaScript** — `language: "javaScript"`, or no `language`, which is what the
first Code node version wrote — imports as `kilasflow.jsCode`, Code
(JavaScript), and runs as written on an engine linked into the binary, in worker
processes apart from the server; no Node.js is involved. `mode` and `jsCode` are
copied as the raw string, byte for byte, never read as an expression, and export
back unchanged. It is blocking only when the body uses something the runtime
cannot run faithfully, named with its line in one sentence — "this node's code
uses an async generator (line 12), which this server does not run. Rewrite that
part of the code, or do the same work with native nodes." The refused
constructs: async generators, `for await`, `import`/`export`, the regex flags
`v` and `d`, `this.getCredentials`, any
`this.helpers` function other than `httpRequest`, `getBinaryDataBuffer` and
`prepareBinaryData`, and `require()` of a module
outside lodash, luxon, crypto, util, buffer and url;
`$secrets` and `$evaluateExpression` fail by name when reached. Binary crosses as
metadata, also on items of an earlier node (`$('Name').first().binary`), and can be
returned; `getBinaryDataBuffer` reads the bytes of the input's files. The time limit counts the
code's own running time (docs: guides/code-javascript).

**Python** becomes `kilasflow.pyCode` where the operator switched it on
(`code.python_enabled`), in the server's own workspace alone: `mode` and `pythonCode` are copied
byte for byte and export back. It has Python's standard library and nothing else, so a top-level
import of any other package is **blocking**, with its line, and one of n8n's older names
(`_node`, `_now`, …) is **lossy**: the code fails when it reaches it. `_items`, `_item`, `_input`,
`_json` and `item.json.name` work. There is no network, no file, no thread and no `asyncio`
(docs: guides/code-python).

Elsewhere Python becomes `kilasflow.foreignCode`, a distinct type from the generic
placeholder: it keeps your source verbatim in `pythonCode`, refuses to compile —
"this node's code is written in Python, which this server does not run." — and
names a likely replacement based on what the body does: a `.reduce(` points at
Aggregate or Summarize, a `.sort(` at Sort, a `fetch(` at HTTP Request. Your ways
forward are the native nodes (Filter, Switch, Set, Sort, Aggregate, Split Out,
Summarize, Remove Duplicates), the body rewritten in `kilasflow.jsCode`, or in
`kilasflow.code`, the Go Code node that compiles to WebAssembly and runs under a
time and memory limit.

A workflow imported before JavaScript ran kept its JavaScript Code nodes as
`kilasflow.foreignCode`; those run now as `kilasflow.jsCode` does, without
importing again.

## Document-level elements

Four things on the n8n document are read and then not carried, or carried only
in part:

| Field | What happens |
| --- | --- |
| `settings` | beyond the timezone, the workflow's own `executionTimeout`, `errorWorkflow`, `executionOrder` and the four execution-saving settings (`saveDataErrorExecution`, `saveDataSuccessExecution`, `saveManualExecutions`, `saveExecutionProgress`, carried and honoured; `"DEFAULT"` is left out, a value n8n would not write is reported **lossy**), reported **dropped**: the caller policy and the rest have no equivalent yet |
| `pinData` | **kept** (FEAT-jrrqs2): a pin naming a node is carried onto the document's `pinData` and a manual run replays it instead of executing the node (production runs ignore pins, as in n8n); a pin naming no node is reported **dropped**, and a paste drops pins (its nodes are renamed on landing) |
| `meta` | reported **dropped**: instance metadata about where the workflow came from means nothing in another installation |
| `staticData` | reported **dropped**: per-workflow scratch space its nodes persist between runs, with no equivalent here |

Three of those carried keys are **lossy** rather than clean: a timezone this
server cannot resolve is not carried (schedules run in UTC), n8n's `-1` "no
timeout" is left uncarried because this server always applies its own budget,
and an `errorWorkflow` is carried as the id n8n held — which resolves only if
that workflow was imported too.

`executionOrder` is the one setting this server states a position on: it always
runs n8n's `v1` order, so `"v1"` (which every export writes) imports silently and
export then import adds no `settings` issue. `"v0"`, any other value or a
non-string is reported **lossy** as `settings.executionOrder`, saying KilasFlow
runs the v1 order, and is not carried. A file with **no** `executionOrder` stays
silent too: n8n would open it in its legacy `v0` order, but the file asked for
nothing, so there is nothing to report.

## Node-level elements

On a **mapped** node one field is reported **dropped**: `webhookId`. n8n's per-node
webhook identity means nothing here; this installation mints its own binding on
activation.

Everything else on a mapped node crosses and is honoured: `disabled`, `onError`
(the legacy `continueOnFail` boolean kept beside it), `alwaysOutputData`,
`executeOnce`, `retryOnFail`, `maxTries` and `waitBetweenTries`. The two numbers
are **clamped rather than refused** — `maxTries` to `workflow.MaxRetryAttempts`
(8), `waitBetweenTries` to `workflow.MaxRetryWaitMilliseconds` (300000) — so a
workflow with a larger budget still imports and one typo cannot become thousands
of calls . An
unsupported node keeps all of this in its capsule instead, and gets it back on
export.

## Going back out

`kilasflow workflow export <workflowId> --format n8n` (`export-workflow`)
reports what the return trip could not carry:

- **an unsupported placeholder** returns as the node it came from, whole, with
  a `lossy` note saying so — it came from n8n and belongs there;
- **a KilasFlow node with no n8n equivalent** is emitted under its own type so
  the graph keeps its shape and edges; n8n will not recognise it and will refuse
  to run the workflow, which is the honest outcome;
- **credential references are not exported**: they are KilasFlow identifiers,
  meaningless in an n8n instance, so they are named as lost and you reattach
  credentials there;
- **a node authored at an n8n typeVersion the translator does not write** is
  exported at the version whose parameter shape was translated: n8n does not
  publish the original, and throws on a version it does not publish.

## Expressions

n8n marks an expression by prefixing a string with `=`. KilasFlow marks one with
`{"mode":"expression","value":"…"}`, and the `{{ … }}` interpolation inside is
the same, so `{{ $json.email.trim() }}` and `$node["Fetch user"].json.name`
survive. Three differences decide what
imports: an n8n expression that assigns, loops, matches with a pattern that looks
ahead or behind, or calls a function this server does not serve fails here, so it
must become a node or a Code node, and the report names it as **blocking**; `$('Name').item` fails loudly
rather than guessing when the paired-item lineage cannot be established; and some
fields are read as written, such as a chat model's name or the field names of a
Sort, so an expression there needs a fixed value instead
(docs: guides/n8n-migration).

The report names that last kind, and an expression the import had no field for,
by `field` and with the expression itself: **blocking** where it decides what the
node sends, writes or picks, **lossy** where it is an option.

## Limits worth planning around

- **A Python Code node runs only where the operator switched Python on**, and a JavaScript one runs on an
  interpreter rather than V8, unless the operator chose Node.js
  (`code.javascript_engine`): tight loops are slower and dates format in English.
- **Anything outside the mapping list imports as a placeholder** that blocks
  activation. Import and read your diagnostics rather than guessing from a
  table: the subset is a measured claim, and `supportedMappings[]` on an export
  is the list this server will stand behind today.
- **n8n's caller policy and the other global settings have no equivalent**:
  `settings` is read for the timezone, the workflow's own `executionTimeout`,
  `errorWorkflow`, `executionOrder` (only the v1 order is honoured) and the four
  execution-saving settings, and the rest is reported dropped rather than
  quietly applied.
- **A revision's report is frozen with it**: read diagnostics on the revision an
  import created, and export the latest revision rather than an unsaved draft.
