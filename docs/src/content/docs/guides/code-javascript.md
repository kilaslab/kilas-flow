---
title: JavaScript code
description: Write JavaScript in a workflow step. What the code can use, where it differs from n8n, and its limits.
---

The **Code (JavaScript)** node (`kilasflow.jsCode`) runs JavaScript that you write. Use
it when no other node reshapes the data the way you need. Most code from n8n's Code node
runs unchanged.

This code groups orders by customer. It reads every item and returns one for each
customer:

```js
const totals = {};
for (const item of $input.all()) {
  const { customer, amount } = item.json;
  totals[customer] = (totals[customer] ?? 0) + amount;
}
return Object.entries(totals).map(([customer, total]) => ({ json: { customer, total } }));
```

![The settings of a Code node with that code in it](../../../assets/guides/node-code-javascript-light.webp)

To work on one item at a time, set **Mode** to *Run once for each item* and return one
object:

```js
return { json: { ...$json, tax: Math.round($json.amount * 0.11) } };
```

There is no npm: `require()` finds only the [modules below](#what-the-code-can-use).

## What the code gets and returns

Your code is the body of an async function, so `await` works.

| Mode | It reads the input from | It returns |
| --- | --- | --- |
| Run once for all items, the default | `items`, `$input.all()`, `$input.first()`, `$input.last()` | A list of items, one object, or `null` for no items |
| Run once for each item | `$json`, `$binary`, `$itemIndex`, `item`, `$input.item` | One item, or `null` to drop it. A list is refused. |

An item is `{ json: { … } }`. If you return a plain object, it becomes the item's
`json`.

In the first mode, `$json`, `$binary` and `$itemIndex` belong to the first item. `items`
exists only in the first mode, and `item` only in the second.

A returned item keeps its [link to the item it came from](/concepts/items-and-lineage/),
so `$('Name').item` works in later steps. If you build new items in another order or
number, set [`pairedItem`](/concepts/items-and-lineage/#in-a-code-node) on each.

## What the code can use

| Name | What it is |
| --- | --- |
| `$('Name')`, `$node['Name']` | A node that ran earlier, with `.item`, `.first()`, `.last()`, `.all()`, `.itemMatching(index)`, `.params` and, for a Loop Over Items, [`.context`](/concepts/execution-model/#loops). They read what an [expression](/concepts/expressions/#read-an-earlier-node) reads, [files](#read-and-make-files) included. |
| `$items('Name', output, run)` | n8n's older form. It reads output 0 unless you name another. |
| `$prevNode` | `.name`, `.outputIndex` and `.runIndex` of the node that handed the item over. In the first mode it is that of the first item. |
| `$jmespath(data, query)` | Picks data with a [JMESPath](/reference/expression-grammar/#jmespath) query, as in an expression. The answer is a copy: a change to it leaves the item as it was. |
| `$workflow`, `$execution`, `$runIndex`, `$nodeVersion` | This workflow and run. `$execution` has `id`, `mode`, `resumeUrl`, `approvalUrl`, `resumeFormUrl`, and `test`, which is true in a [test run](/guides/test-runs/). |
| `$vars`, `$env` | The workspace's [variables](/reference/expression-grammar/#variables), and the [environment variables](/concepts/expressions/#environment-variables) the operator allows. |
| `$now`, `$today`, `DateTime`, `Duration`, `Interval` | Luxon, in the workflow's time zone. |
| `console.log`, `info`, `warn`, `error`, `debug` | Printed text is in the **Console** tab of the node in the run, also when the code fails. `console.time`, `group`, `count` and `assert` do nothing. |
| `NaN`, `Infinity` | JSON has neither. They are passed on as `null`, and the **Console** tab names the fields. |
| `Buffer`, `URL`, `URLSearchParams`, `TextEncoder`, `TextDecoder`, `atob`, `btoa`, `structuredClone`, `queueMicrotask`, `Intl`, `crypto`, timers | As in Node.js, but `crypto.subtle` is refused. Timers end with the run. |
| `require()` | `lodash` (4.18), `luxon` (3.7), `crypto`, `util`, `buffer` and `url`. `crypto` has hashes, HMAC, random values, `timingSafeEqual`, PBKDF2, scrypt, and AES in CBC, CTR and GCM. |

## Helpers and static data

Three functions of `this.helpers` work. Requests you start together with `Promise.all`
run at the same time.

### Send a request

`this.helpers.httpRequest(options)` follows the same [outbound
rules](/concepts/safety-boundaries/#outbound-http) as the HTTP Request node, so it
cannot reach a private address the operator has not allowed. It cannot use a credential.

- The options are `url`, `baseURL`, `method`, `headers`, `qs` (with `arrayFormat`),
  `body`, `json`, `auth`, `timeout`, `disableFollowRedirect`, `maxRedirects`,
  `returnFullResponse`, `encoding` (`arraybuffer`, `text` or `json`) and
  `ignoreHttpStatusErrors`. Others that would change the request, such as `proxy` and
  `skipSslCertificateValidation`, are refused.
- `returnFullResponse` gives `{ body, headers, statusCode, statusMessage }`.
- A status outside 2xx throws "Request failed with status code 404". The error has
  `status`, and a `code` of `ERR_BAD_REQUEST` for a 4xx or `ERR_BAD_RESPONSE` for the
  rest, but not the body. To read the body, set `ignoreHttpStatusErrors` and
  `returnFullResponse` to `true` and check `statusCode`.

### Read and make files

An item's `binary` holds each file's `id`, `fileName`, `mimeType`, `fileExtension` and
`fileSize`, never its bytes.

- `this.helpers.getBinaryDataBuffer(itemIndex, propertyName)` gives the bytes of a file
  of the node's input, as a `Buffer`.
- `this.helpers.prepareBinaryData(buffer, fileName?, mimeType?)` stores a file and gives
  what you put in an item's `binary`.

Items of an earlier step have their `binary` too: `$('Download').first().binary.data`. You
can return it, which brings back a file that a step in between dropped. Its bytes can't be
read there, only those of the step's own input.

The next step gets a file only if your code returns it. An entry with base64 text in
`data`, and optionally `fileName` and `mimeType`, also becomes a file.

### Remember something between runs

`$getWorkflowStaticData('global')` gives an object that the workflow keeps between runs,
and `$getWorkflowStaticData('node')` one for this node. Change it, and it is saved when
the run ends or starts to wait.

- A run from the editor or through the API keeps its changes to itself, also after a Wait,
  and saves nothing. Runs from a trigger save. In n8n, a run through the API saves too.
- A cancelled run saves nothing, and neither does code that throws.
- Each object holds at most 256 KiB as JSON. It is deleted with the workflow, and an
  import from n8n does not bring it.

## What is refused, and when

Some JavaScript would give a wrong answer here, so it is refused with an error that
names it and its line. The editor and an import report these before the workflow can be
activated:

- async generators, `for await`, `import` and `export` (use `require()`)
- the regular-expression flags `v` and `d`
- `this.getCredentials`, and every other function of `this.helpers`. Use an HTTP Request
  node for a call that needs a credential.
- `require()` of a module that is not in the list above
- code longer than 128 KiB

These fail when the code reaches them: `$evaluateExpression`, `$input.params`,
`$input.context`, `$secrets`, `$execution.customData`, an earlier run of a node than its
latest, and a date in a locale other than `en`, `en-US`, `en-CA` or `en-GB`.

A few mistakes, such as declaring a `let` twice, show as a `SyntaxError` when the node
runs and not when you save.

## When the code fails

An uncaught error fails the node, also one from a timer or a rejected promise. A promise
that nothing can settle fails at once.

If the node's **On error** setting lets it continue:

- *Run once for all items* gives one error item for the whole batch.
- *Run once for each item* gives an error item for each item that failed, and the others
  pass through. On the error output, that item keeps its own fields.

**Retry on fail** does not run the code again then. `{{ $json.error }}` is the message
and the line, such as `out of stock [line 3]`. For other nodes, `error` is an object with
`message` and `node`.

## Differences from n8n

The [migration guide](/guides/n8n-migration/#the-code-node) says what an import does to
a Code node. Your code may notice these:

- **Heavy computing is slower than in Node.js.** The code runs on our version of
  [goja](https://github.com/dop251/goja), an interpreter. It is quick at loops over
  numbers and arrays. Code that mostly calls its own small functions or builds text can
  take ten times longer or more. Reshaping 1,000 items takes about 20 ms. The server can
  use [Node.js](#the-nodejs-engine) instead.
- **The Function and Function Item nodes are not imported.** Move their code into a Code
  node that runs once for all items (Function) or once for each item (Function Item). In a
  Function Item, `item` was the item's fields, so begin that code with `const item = $json;`.
- **A step saved before 0.2.0 reads dates more loosely**: `new Date("0812-3456-7890")` is a day in the
  year 7890 there, and an *Invalid Date* in a new step, as in n8n. *Results as before 0.2.0* in its
  **Settings** switches that off.
- **`\p{…}` in a regular expression has no `Script_Extensions`, `XID_Start` or `Changes_When_…`.** They
  are a syntax error.
- **JavaScript's own `Date` is on the server's clock**, UTC in our image. `getHours()` and
  `new Date(2026, 1, 1)` don't follow the workflow's time zone. Use `DateTime`, or set `TZ` on the
  container.
- **`moment` is not there.** Use Luxon. `NODE_FUNCTION_ALLOW_BUILTIN` and
  `NODE_FUNCTION_ALLOW_EXTERNAL` have no counterpart.
- **Luxon's `toRelative()` answers in English**, and `Intl.RelativeTimeFormat` is
  refused. Numbers format in any locale.
- **The time limit is 10 seconds**, where n8n allows 300. Waiting for a helper does not
  count.
- **More than 10,000 nested calls end the run.** The code cannot catch that.
- **A failed `httpRequest` throws an `Error`**, so `err instanceof Error` is `true`. It
  has no `config`.
- **Some messages differ.** Reading a property of `null` says "of undefined".
  `err.stack` is text, and `Error.captureStackTrace` does not exist.

The Sort node's **Code** comparator has the same rules, and must return a number. Write
`return a.json.x - b.json.x`, because `a.json.x > b.json.x` fails.

## The Code Tool

**Code Tool** (`kilasflow.codeTool`) is JavaScript that an AI Agent calls. Connect it to
the agent's **Tools** input, and give it a name and a description the model reads. The
code reads `query` and returns the answer:

```js
return query.toUpperCase();
```

- **Input.** `query` is the text the model sent. Turn on **Specify input schema** to get
  an object instead. Arguments that don't match the schema are refused before the code
  runs. The example or the schema may be an expression, read for each item of the agent.
- **The agent's item.** `$json` is the item the agent is answering, and `$itemIndex` its
  place. `$('Name').item` is the item of an earlier step that it came from. `$json.query`
  is always what the model sent, also where the item has a field of that name.
- **Answer.** Return a string or a number. For an object, return
  `JSON.stringify(value)`: anything else is the error *wrong output type returned*. An
  answer is cut at 64 KiB.
- **Failures.** The model reads the error, and the agent goes on.

The helpers, limits and refusals are those of the Code node.

## Limits and configuration

A node's **Time limit** can lower the server's, never raise it. Each key is described in
the [configuration reference](/operate/configuration-reference/#code).

| Limit | Default | Key |
| --- | --- | --- |
| Whether the node runs at all | on | `code.javascript_enabled` |
| What runs the code | goja | `code.javascript_engine`, `code.javascript_node_path` |
| Running time | 10 s | `code.javascript_timeout` (at most 5 m) |
| Input, as JSON | 32 MiB | `code.javascript_max_input_bytes` |
| Returned items, as JSON | 16 MiB | `code.javascript_max_output_bytes` |
| Console output kept | 64 KiB | `code.javascript_max_console_bytes` |
| Helper calls, per run, or per item in *Run once for each item* | 100 | `code.javascript_max_host_calls` |
| Memory in use, per worker | 1 GiB, or half the container's memory limit where that is less | `code.javascript_heap_ceiling_mb` |
| Scripts at once. The next one waits. Tenants take turns. | one per CPU, and one per 64 MiB of the container's memory | `code.javascript_max_concurrent` |
| The user and group of the workers, on Linux | unset | `code.javascript_worker_uid`, `code.javascript_worker_gid` |

One helper call moves at most 32 MiB, and a response also has to fit in
`outbound.max_response_bytes`. One `$jmespath` query reads and answers with at most
32 MiB. A script can have 10,000 timers at once.

Each script at work has a worker process, so plan memory for that many workers beside
the server. An idle one takes a few tens of MiB. A script that hangs or runs out of
memory costs its own worker and nothing else.

## The Node.js engine

If your workflows compute a lot, the server can run the same code on a Node.js you
install:

```yaml
code:
  javascript_engine: node          # goja by default
  javascript_node_path: ""         # empty: the node on the server's PATH
```

It needs Linux, Node.js 22.8 or later, and a kernel with landlock that lets the server
create user, PID, network and IPC namespaces. The server checks this at its start and
refuses to boot if something is missing.

The published image has no Node.js. In a container, use an image of your own and a
seccomp profile that allows `clone` with `CLONE_NEWUSER`, which Docker's default one
refuses. This engine is [less strictly
confined](/concepts/safety-boundaries/#workers-of-the-nodejs-engine) than goja.

Node.js is faster at code that computes a lot, and hardly differs for small scripts. A worker
takes 150 to 200 MiB of memory instead of 25, and starts in about 80 ms instead of 23.

The globals, modules, helpers, refusals and limits are the same on both. Some messages
have V8's words, code can catch a stack overflow, and code that runs out of memory loses
what it printed.

## Security

Anyone who can edit a workflow can write code, so the server treats it as hostile:

- The code runs in a worker process apart from the server. It has no files, no
  processes, no credentials, and no network but `httpRequest`.
- `eval` and `new Function` work, and reach no more than the code itself.
- Every run starts with fresh globals. A worker never runs two tenants' code.

[Safety boundaries](/concepts/safety-boundaries/#the-javascript-code-node) says what
confines a worker on Linux and elsewhere.
