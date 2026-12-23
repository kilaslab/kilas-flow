---
title: Test runs
description: Tell a customer trying a workflow from a real run, so a test doesn’t send a real message.
---

When a person presses Execute in the editor to try a workflow, a node that calls
your API could send a real message to a real customer. KilasFlow does not stop
that by itself. It tells your API which kind of run is calling, in a header on
every request a node pack makes, and your API decides what to do: check the
request and stop, use a sandbox, or refuse.

A run from the editor is a **real** run unless the person turned test mode on, or
your backend turned it on for every run of an [embedded
editor](#marking-a-run-as-a-test).

## The headers every pack request carries

Every HTTP request a node pack makes while a run executes it carries three
headers:

| Header | Value |
| --- | --- |
| `X-KilasFlow-Execution-Id` | The execution's id, the one `GET /api/v1/executions/{id}` reads. |
| `X-KilasFlow-Execution-Mode` | What started the run: `manual`, `webhook`, `schedule`, `poll`, `hostEvent`, `tool` or `subworkflow`. The same value as `$execution.mode`. |
| `X-KilasFlow-Execution-Test` | `true` for a test run, `false` for every other run. Always present, so a missing header means the request did not come from a KilasFlow run. |

"Every pack request" means:

- each request of a declarative (routing) pack, including its pagination
  requests and the binary downloads it makes for an item;
- each `http` host call of a WebAssembly pack.

The engine sets the headers **after** the pack's own headers, so a pack cannot
forge them: a pack that sends `X-KilasFlow-Execution-Test: false` on a test run
is overruled, and the request carries exactly one value, `true`.

Requests that are not part of a run carry none of them: a credential test, an
editor's option list (`loadOptions`), and a trigger's subscribe and unsubscribe
calls at activation. The built-in HTTP Request node does not send them either:
it calls any URL a workflow names, and a third party has no use for your
execution ids.

## Reading the run that calls you

The run in `X-KilasFlow-Execution-Id` is in the history before its first pack
request leaves, so your API can read it with the tenant's key while the request
waits. `GET /api/v1/executions/{id}` answers with status `running` and, in
`input`, what the run started on: the event's `payload`, a tool call's `input`
and `context`, a webhook's body. That is how a node can act on "this
conversation" without the author mapping an id into it. It holds for a workflow
that keeps no run data too: its run is removed only after it ended.

- **A sub-workflow's run is a run of its own.** Its `input` is the items it was
  given. `parentExecutionId` names the run that called it; a run started in the
  background has `actorKind: "workflow"` instead, and `actorId` is that run.
  Follow either upward to the run that has the context.
- **A fast API Endpoint is the exception.** With
  [Execution set to Fast](/concepts/api-endpoints/#durable-or-fast), a run is written after it
  ended, so a pack request it makes names a run that cannot be read yet.
- Read it as data. Anyone who may run the workflow by hand chooses its input, so
  check that an id you find there belongs to the tenant whose key called you.

## Marking a run as a test

A run is a test run when whoever queued it said so. Nothing marks a run as a
test by guessing: a manual run from the editor is a real run unless the person
turned test mode on, because people also use Execute to do real work once.

- **Editor:** the flask button beside Execute turns test mode on for every run
  started from the canvas while it is on: Execute, Execute step and the Chat
  panel. It is off when the editor opens.
- **API:** `"test": true` in the body of `POST /api/v1/workflows/{id}/run` or
  `POST /api/v1/workflows/{id}/run-draft`.
- **Embedded editor:** mint the session with `testRuns: true` and every run it
  queues is a test run: Execute, Execute step, Chat and a retry of a real run.
  The toolbar says "Test mode" and has no switch for it. The server holds the
  session to it, so a changed frame cannot get around it. Runs that triggers
  start are not affected: an active workflow does its real work.
- **Host SDK:** `runWorkflow(id, input, { test: true })` or
  `runWorkflowDraft(id, document, { test: true })`.

The mark follows the run:

- a **retry** of a test run is a test run, whichever revision it runs;
- a **sub-workflow** run that a test run calls is a test run, and so is the
  error workflow a failed test run starts;
- a test run that **waits** and resumes is still a test run.

The execution reads `"test": true` in its API resource, so the run history can
show it, and expressions read it as `$execution.test`.

## What your API does with it

The contract is the header; the behaviour is yours. Three answers fit most
products:

1. **Validate, then stop.** Check the request exactly as a real one, answer with
   the response a real call would produce, and skip the side effect. A
   "send message" endpoint answers `201` with a message id that was never sent.
2. **Route to a sandbox.** Send the call to a test tenant or a sandbox account of
   the downstream provider.
3. **Refuse.** Answer `409` with a clear message ("test runs cannot send
   messages") when a trial cannot be answered honestly. The node fails with your
   message, and the person sees why.

Reads can usually ignore the flag: a list of contacts is the same list in a
test run.

A minimal check, in any framework:

```ts
const testRun = request.headers.get('x-kilasflow-execution-test') === 'true';
if (testRun) {
	return Response.json({ id: `test_${crypto.randomUUID()}`, status: 'queued', test: true }, { status: 201 });
}
```

## Inside a workflow

A workflow can make the same decision itself, for nodes that are not yours:

```text
{{ $execution.test ? 'sandbox@example.com' : $json.email }}
```

An IF node on `{{ $execution.test }}` keeps a test run away from the branch that
emails customers. JavaScript code reads the same flag:

```js
if ($execution.test) return items;
```

## Source

- `internal/engine/execution_headers.go`: the three headers and the rule that
  they override the pack's.
- `internal/routing/executor.go` and `internal/wasmpack/hostcalls_http.go`: the
  two request paths that set them.
- `internal/repository/execution_plans.go` and `executions.go`: where the mark is
  stored and carried to retries and sub-workflow runs.
