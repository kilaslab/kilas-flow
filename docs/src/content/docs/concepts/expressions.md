---
title: Expressions
description: "Use data from earlier steps in any field, with {{ }}. What you can write there, and what you can’t."
sidebar:
  order: 4
---

An expression puts data from the workflow into a field. It is JavaScript between `{{`
and `}}`, and `{{ $json.email }}` is the `email` of the current item:

```
{{ $json.email.trim().toLowerCase() }}
{{ $json.total > 100 ? 'large' : 'small' }}
{{ $json.items.map(i => i.price) }}
Hello {{ $json.name }}, your order ships on {{ $now.plusDays(7).format('yyyy-MM-dd') }}.
```

In the editor, type `{{` in a text field. It switches to **Expression**, adds the
closing braces, and suggests the fields and nodes you can read. Data, functions, text in
quotes and numbers each have a colour, so what is filled in stands apart from what is
sent as written. After a run, the line
under the field shows the result for an item of that run, or the error. The arrows step
through the items.

![A field in Expression mode: 1, the switch between Fixed and Expression. 2, the result for an item of the last run](../../../assets/guides/expression-result-light.webp)

## What you can read

| Name | What it reads |
| --- | --- |
| `$json` | The fields of the current item |
| `$binary` | The [files](/guides/files/) of the current item: `$binary.data.fileName` |
| `$('Name').item` | The item of an earlier node that this one came from |
| `$('Name').first()`, `.last()`, `.all()` | Items of an earlier node |
| `$node["Name"].json.field` | A field of the matching item of that node |
| `$input` | The items this node received, with `.item`, `.first()`, `.last()` and `.all()` |
| `$now`, `$today` | This moment, and the start of today |
| `$execution.id`, `$workflow.name` | This run, and this workflow |
| `$itemIndex`, `$runIndex` | The position of the item, and the run of this node, both from 0 |
| `$vars.KEY` | A [variable](/reference/expression-grammar/#variables) of the workspace |
| `$env.KEY` | An [environment variable](#environment-variables) the operator allows |
| `$fromAI('name')` | A value the AI agent fills in, in a field of a tool |
| `$tool.name`, `$tool.parameters` | The tool an agent wants to use, in a [Human Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs) |
| `$response`, `$request`, `$pageCount` | The last answer, the last request and the pages so far, in an HTTP Request that [gets more pages](/guides/lists-in-pages/) |

The [expression grammar](/reference/expression-grammar/) lists every name and function.

## Read an earlier node

`$('Webhook').item.json.body.id` finds the item that the current one came from, through IF,
Set, Sort, Merge and loops. If there is no single such item, the expression fails and
says why. [Items between steps](/concepts/items-and-lineage/) has the cases. Use
`.first()`, `.last()` or `.all()` to choose for yourself.

When the earlier node has several outputs, these three read the one that leads here.
After an IF's *false* branch you get the false items. A node that does not lead here is
read at its first output. To name an output, count from 0: `.all(1)` is the *false*
branch of an IF.

In a loop, only a node's latest run can be read. Reading an earlier one is an error.

## Missing values

A path that does not exist gives nothing, at any depth. A function called on a missing
value fails the node:

```
{{ $json.missing }}                →  null
name: {{ $json.missing }}!         →  "name: !"
name: {{ $json.emptied }}!         →  "name: !"     a field that is null
{{ $json.missing.trim() }}         →  cannot read trim() of undefined
{{ $json.missing?.trim() }}        →  null
{{ ($json.missing ?? '').trim() }} →  ""
```

A text that is JSON needs its `null`, such as the body of a request. A text counts as JSON if
it begins with `{` or `[` and ends with `}` or `]`. There a field that is null stays `null`, but
not between quotes. A field that does not exist is nothing there too, so write `?? null`:

```
{"note": {{ $json.emptied }}}          →  {"note": null}
{"note": "{{ $json.emptied }}"}        →  {"note": ""}
{"note": {{ $json.missing ?? null }}}  →  {"note": null}
```

A workflow saved before 0.2.0 writes the word `null` in any text, until you switch that off in its
settings.

So write `?.` or `??` before a function on a field that may be absent.

An object leaves out members that are missing:
`{{ { name: $json.name, note: $json.note } }}` sends no `note` when there is none. Write
`$json.note ?? null` to send a `null`.

Other mistakes also fail the node, with a message that names them. Examples are a
function that does not exist, a node that has not run, and an `$env` name that is not
set. The editor marks many of them, but you can still save and run the workflow.

## Numbers written as text

A form, a query and a CSV file give numbers as text. A setting for a number, such as the
amount of a Wait, takes `"3"`, `"1.5"` and `"1e3"` as those numbers. `"3,5"` and `"1.500"`
are not taken, as people read them in two ways. Say which you mean:

```
{{ $json.amount.replace(',', '.') }}   3,5 is three and a half
{{ Number($json.amount) }}             1.500 is one and a half
{{ $json.amount.replace('.', '') }}    1.500 is fifteen hundred
```

## Dates

`$now` and `$today` use the time zone in the workflow's settings, or the server's
[`execution.default_timezone`](/operate/configuration-reference/#executiondefault_timezone),
which is UTC unless it was changed. As text, a date is ISO 8601 with its offset.
`format` takes [Luxon's tokens](/reference/expression-grammar/#format-tokens), such as
`yyyy-MM-dd`.

## Environment variables

`$env.SLACK_URL` reads the server's variable `KILASFLOW_WORKFLOW_ENV_SLACK_URL`. No
other variable can be read, so the server's own settings and secrets stay out of reach.
A name that is not set is an error.

:::caution
Every workflow in every tenant can read what you export with this prefix. Put secrets in
[credentials](/concepts/credentials/).
:::

## What an expression can't do

It computes one value. It cannot loop, change a variable, load a module, open a file or
reach the network. Regular expressions, `new Date()` and `const` inside a function work, with
[a few limits](/reference/expression-grammar/#syntax). Use an **IF** or **Switch** for a branch, a **Set** node to
shape data, and a [Code node](/guides/code-javascript/) for a longer computation.

What an AI model writes into `$fromAI('id')` is only text. If it writes
`{{ $env.TOKEN }}`, that is not evaluated.

## In a workflow file

Expressions work at any depth of a node's parameters. In KilasFlow's JSON, mark each one
with an object:

```json
{ "parameters": { "chatId": { "mode": "expression", "value": "{{ $json.from.id }}" } } }
```

Without the mark, `{{ }}` is plain text: an If compares the braces and matches nothing.
The editor points such a text out, and so do `workflow validate` and the answer of a save.
n8n marks an expression with a leading `=` instead, and import and export translate
between the two:

```json
{ "parameters": { "chatId": "={{ $json.from.id }}" } }
```

`GET /api/v1/expression-grammar` lists every name and function for programs.
