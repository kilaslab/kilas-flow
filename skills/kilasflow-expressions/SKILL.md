---
name: kilasflow-expressions
description: Use when a node parameter must read or transform a value from the data flowing through a workflow, or when an expression was refused, resolved to null, or read a field from the wrong item. Triggers on "{{ }}", "$json", "$node", "$now", Luxon, "expression error".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow node describe
  - kilasflow node grammar
  - kilasflow variable list
  - kilasflow variable create
  - kilasflow variable update
  - kilasflow variable delete
  - kilasflow run
  - kilasflow exec get
  - kilasflow exec trace
kilasflow_operations:
  - get-expression-grammar
  - list-variables
  - create-variable
  - update-variable
  - delete-variable
  - list-node-types
  - run-workflow
  - get-execution
  - stream-execution-events
kilasflow_nodes:
  - kilasflow.code
  - kilasflow.jsCode
  - kilasflow.set
kilasflow_expression_roots:
  - $json
  - $binary
  - $input
  - $node
  - $items
  - $(
  - $now
  - $today
  - $env
  - $execution
  - $fromAI
kilasflow_not_shipped: []
---

## Non-negotiables

1. The allowlist is the server's, not yours. A body must begin with a root on a fixed list, and every call resolves against a closed set of names. Read the live list with `kilasflow node grammar` (`get-expression-grammar`) before writing a root or a function you have not seen served: a name recalled from another tool resolves to nothing here.
2. A parameter is evaluated only when it carries the marker: `{"mode": "expression", "value": "{{ … }}"}`. A plain string containing `{{ }}` is still data. A text with `{{ $json… }}` and no marker is compared or sent with its braces, so an If matches nothing: `kilasflow workflow validate` and the answer of a save warn of it. n8n's leading `=` is translated by the importer and never reaches the evaluator.
3. Prove an expression before you trust it. `get-expression-grammar` returns the surface rather than a value, so evaluate against a finished run instead: `kilasflow debug eval --execution <executionId> --node <nodeId> '<expression>'` (`eval-expression`) reads the node's stored trace, and a fresh `kilasflow run <workflowId> --wait` (`run-workflow`) produces one to read.
4. `$env` is not the process environment and an expression is not where a secret goes: `$env` reaches only variables exported as `KILASFLOW_WORKFLOW_ENV_*`, and a credential is attached to a node by id.

## Strong defaults

- Start from the validated example: `kilasflow skills show kilasflow-expressions --reference EXAMPLE.md` computes values in two Set nodes, reads one node from the next by name, and keeps a plain `{{ }}` string as text.
- Read the parameter you are about to fill: `kilasflow node describe <type>` (`list-node-types`) prints the keys, their kinds and which of them accept a value. The body of an expression parameter may mix literal text with `{{ }}` placeholders.
- A value many workflows share is a variable, read as `$vars.KEY`: `kilasflow variable list` (`list-variables`) prints them, and `kilasflow variable create <key> --value <text> --yes` (`create-variable`), `kilasflow variable update <variableId> --value <text> --yes` (`update-variable`) and `kilasflow variable delete <variableId> --yes` (`delete-variable`) change what every workflow reads from its next run on. It is stored as plain text, so never a secret.
- The current item is `$json`: `{{ $json.email }}`. A path that does not exist resolves to undefined — null on its own, nothing when mixed with text, as is a field that is null (a text that is JSON keeps the null outside quotes) — while a structural mistake names the path and fails the node (docs: reference/expression-grammar).
- A file on the item is `$binary.<field>`: `{{ $binary.data.fileName }}`, with `mimeType`, `fileExtension` and `fileSize` beside it. An item without that file reads undefined. The bytes are for a node such as `kilasflow.extractFromFile`.
- An earlier node's corresponding item is `$node["Name"].json.field`: the paired item when the runtime recorded lineage, otherwise the item at the same position, and never the first item.
- A node's whole output is reached through `$('Name')`: `.first()`, `.last()`, `.all()` and `.params` answer for a node that has produced output in this run, while `$('Name').item` is the single paired item and refuses with a reason when that node emitted several or lost provenance (docs: concepts/items-and-lineage).
- The input side answers both spellings: `$input.item`, `$input.first()`, `$input.last()` and `$input.all()` are n8n's API, and `$input.main[0].field` reads the port map by name.
- Items as a list are `$items('Name')` for a named node and `$items()` for this node's own input; naming a node that produced nothing is an error rather than an empty list.
- Dates: `$now` and `$today` are one instant for the whole evaluation of a parameter tree, read in the workflow's `settings.timezone` and falling back to UTC, so `$today` is the local calendar day. `format` and `toFormat` take Luxon tokens — `yyyy-MM-dd`, `d. MMM. y` — not Go's reference layout, and the getters `.year`, `.hour`, `.weekday` read like properties (docs: reference/expression-grammar).
- n8n's common JavaScript works as it is: `$json.title.replace(/\s+/g, '-')`, `new Date($json.at).toISOString()`, `{ ...$json, sent: true }`, `rows.map(r => { const t = r.a * r.b; return t })`. A pattern that looks ahead or behind or matches a group again, a loop and an assignment are refused; those need `kilasflow.jsCode` (docs: reference/expression-grammar).
- `$fromAI('name')` is a marker an AI agent fills, valid only inside a parameter an agent fills; anywhere else it is an error rather than a value.
- Shaping many fields is the `kilasflow.set` node's job: its assignment collection holds `{name, type, value}` rows whose values are expressions, so one node replaces a pile of repeated expressions.
- Reach for a Code node last, `kilasflow.code` or `kilasflow.jsCode`. A parameter expression is evaluated by the runtime as the node runs, once per item, while the Go Code node is a WebAssembly program compiled on demand under a time and memory limit, and it is `Unavailable` on a deployment with no toolchain (docs: concepts/node-registry); the JavaScript Code node runs a script in a worker process. Either hides the transformation inside a body the document and the trace do not show.
- `$execution.id` and `$execution.mode` name the run, which is what lets an outgoing body carry a per-run identifier.
- When an expression fails, read the node run rather than guessing: `kilasflow exec trace <executionId>` (`stream-execution-events`) shows the live feed and names the failing node, and `kilasflow exec get <executionId>` (`get-execution`) carries each node run's error payload as `{code, message}` — the message is the one the evaluator produced, such as `expression root "$foo" is not supported`.

## Decision tree

```
what should the parameter read?
|
+-- a field of the item being processed
|     -> {{ $json.field }}          (missing path yields null, not an error)
|
+-- a field of another node's output
|     -> $node["Name"].json.field   the item corresponding to this one
|        or $('Name').first() / .last() / .all() when the count is not one
|        or $('Name').item when exactly one item and provenance is intact
|
+-- every item of a node, or of this node's input
|     -> $items('Name') / $items()
|
+-- everything arriving on a port
|     -> $input.all(), or $input.main[0].field for one port by name
|
+-- the clock
|     -> $now / $today, then .format('yyyy-MM-dd') with Luxon tokens
|
+-- a parameter an AI agent fills
|     -> $fromAI('name')
|
+-- a value only the process knows
|     -> $env.KEY (exported as KILASFLOW_WORKFLOW_ENV_KEY); a missing key is an error
|
+-- a loop, an aggregate, or a helper function
|     -> kilasflow.code (compiled, sandboxed, bounded) - the escape hatch, not the default
|
+-- many fields shaped from one item
      -> kilasflow.set with an assignment collection
```

`kilasflow debug eval --execution <executionId> --node <nodeId> [--run <n>] [--item <n>] [--output <n>] '<expression>'` evaluates an expression against a finished run's stored trace, as that node's parameters saw it — the item it received, its run index and the nodes before it — so a reference can be checked without another run. With `--output <n>` it is evaluated as a node connected to that output of `--node` would see it, which checks an expression for a step that is not in the workflow yet.

## Anti-patterns

- "I'll write a Code node to pull one field out" → a compiled sandbox program, a build step and a toolchain dependency for a single read that the parameter language already does → write the parameter as an expression; keep a Code node (`kilasflow.jsCode` or `kilasflow.code`) for loops and aggregation.
- "`$node['X'].json` is the first item of X" → on a multi-item flow that silently repeats one row → it is the item corresponding to the current one; ask for a specific one with `$('X').first()`, `.last()` or `.all()`.
- "`$('X').item` gave me a refusal" → the named node emitted several items or lost provenance, and the message names which → `.first()`, `.last()` or `.all()`; do not reach for the first item by reflex.
- "My expression returned null" → a missing path is undefined by design, not a bug → check the field name against the item; a crash instead means a structural fault: an unsupported root, an unknown callable, a node that never ran, or a value whose lineage is unknown.
- "`$env` is empty / `$env` failed" → only variables exported with the `KILASFLOW_WORKFLOW_ENV_` prefix are visible, and a key that is not there is a loud error rather than an empty string → export the prefixed name.
- "`$json.total / 2` gave a concatenated or rounded answer" → arithmetic on a field that is not a number, which is ordinary in JSON that came from somewhere else → convert explicitly with the value methods (`toNumber`, `toFixed`) before computing.
- "`format('YYYY-MM-DD')` did not render the date" → that is a Go reference layout, and this dialect reads Luxon tokens, where only `yyyy` is the four-digit year and a token outside the supported subset is emitted as written → use `yyyy-MM-dd` and check the token table (docs: reference/expression-grammar).
- "I'll rewrite every field with an expression in each node" → the same reads repeated and drifting apart → one `kilasflow.set` with an assignment collection.
- "It saves, so the expression is valid" → a save does not read expressions → `kilasflow workflow validate --file wf.json` names one that does not parse, calls an unknown function, or reads an unknown root or a node the workflow does not have; what an item holds shows only in a run, so run it and read the trace.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are writing your first expression, or need the marker, a node lookup and a literal brace string shown in a document that runs |
| EXPRESSION_ROOTS.md | you need the root table, what each root yields, the node accessors, the lineage rule, the `$env` narrowing, or the date dialect |
