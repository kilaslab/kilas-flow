---
title: How a run works
description: What happens between the moment a workflow starts and the moment its result is recorded, and what happens if the server stops in between.
sidebar:
  order: 2
---

Starting a workflow puts a **run**, also called an execution, in a queue. A
worker takes it from there, runs the steps, and by default records what went
into and came out of each one. A run that has to wait is saved, and its worker
goes on to another run.

One fact to remember: if the server dies in the middle of a run, another worker
starts that run again **from the first step**. A step that had already sent an
email or charged a card can do it a second time.

Read this before the other concept pages. They each explain one part of what
happens here.

## A workflow is saved as versions, and a version is what runs

`POST /api/v1/workflows` stores an immutable snapshot. Every save appends a new
one, so a workflow is a name and an activation state with a history of revisions
behind it, and `/workflows/{id}/versions` lists them.

An execution is pinned to one version at the moment it is queued, and reads its
document back from that pin. That is why editing a workflow cannot change what a
run in flight is doing: the run is not holding a workflow ID and looking it up
again, it is holding a version.

One kind of run is the exception. `POST /api/v1/workflows/{id}/run-draft` runs
the document in the request, which is how the editor's Execute works on unsaved
edits. No version is created. The draft is stored with its execution only
(`draft: true` on the record, `GET /executions/{id}/document` to read it back)
and is deleted with it. The document passes the checks a save of it would, and
a scoped key or an embed session needs `workflow:write` as well as
`workflow:run`.

## Pinned data and partial runs

A document can pin a node's output (`pinData`, keyed by node name). **Only a
manual run uses pins**: it feeds the pinned items as the node's output and
records the node as `pinned` instead of executing it. A run started by a
webhook, a schedule, a poll, a host event or another workflow ignores pins and
executes every node, and so does a retry of such a run. Activation validates
the workflow the same way, without its pins.

A manual run can also stop at one node. `destinationNodeId` on the run request
runs that node and the nodes it needs, and nothing after it;
`destinationMode: "exclusive"` runs only the nodes before it. Such a run builds
on the workflow's most recent finished manual run (`reusedExecutionId`): a node
above the destination is fed its output from that run, and recorded as
`reused`, when nothing that could change the output has changed. That means the
node, the connections into it and every node above it are the same in both
documents, and it ran once and succeeded. A trigger is reused when the new run
starts from it and names no input, or the same input. Anything else executes. Three kinds of
output are never reused, because the stored trace is not what the node
emitted: datastore rows, values the trace redacted, and binary attachments.

## Compilation happens before an execution record exists

A document is validated in two stages, and the split matters because they refuse
different things.

`workflow.DecodeDocument` checks the shape: strict JSON field names via
`DisallowUnknownFields`, the required object and array fields that a zero-valued
Go struct cannot represent, and the structural rules a document must satisfy on
its own. Parameter and settings maps stay deliberately open here, because only
the node catalogue knows what belongs in them.

`workflow.Compile` then does everything that needs the catalogue, and produces
the IR, a validated, copied graph the engine executes. The copy is the point:
`IRNode` does not embed `Node`, so a later mutation of the canonical JSON cannot
change a compiled execution plan.

Compilation is where a workflow is refused for a reason a user can act on, each
with its own stable error code:

| Code | What it means |
| --- | --- |
| `node.unknown_type` | no such node type is registered |
| `node.unknown_version` | the type exists, but not at a version this install can resolve |
| `node.not_available` | the node type exists, but is scoped to other tenants and is not available to this one |
| `port.unknown` | a connection names a port the node does not have |
| `port.incompatible` | the two ends speak different connection channels |
| `port.full` | the port's `maxConnections` is already taken |
| `port.required` | a port that must be connected is not |
| `port.node_not_allowed` | the port restricts which node types may connect there |
| `config.required` | a parameter this node needs, in this configuration, is missing: absent, blank text, an empty expression, a locator with nothing chosen, or an empty list (when validating, activating or running manually; a run of an already-active version counts only an absent one) |
| `config.invalid` | a parameter is present and wrong |
| `workflow.invalid_topology` | the graph itself is wrong: empty, a connection naming a node that is not there, a duplicated connection, or a cycle that is not a declared loop |

Three of those are worth dwelling on. `port.full`, `port.required` and
`port.unknown` are deliberately separate codes rather than one, because "this
port is full", "this port must be connected" and "this port does not exist" are
three different problems for a user to fix and one code for all three tells them
nothing. `config.required` is computed per node rather than read from a static
list, because required-ness depends on which fields are visible: a Telegram
node's chat ID is required only when the resource is `message`. And
`workflow.invalid_topology` covers cycles: a back edge is legal only when its
target is a node whose definition declares `LoopEntry`, so a loop somebody built
on purpose compiles and an accidental cycle does not.

Compilation judges the document, not the items. What a node needs from the
items it receives is a run-time fact, because a manual run's input or the node
upstream can supply it. An Embeddings node with no `text` on its item, or an
Extract From File node with no file on its item, therefore compiles: the run is
queued with `202`, and then fails on that node with the reason named ("item 1
carries no text to embed", "item 1 has no binary property \"data\""). A
requirement the document alone shows is still refused before the run. One
example is the internal Vector Store on a PostgreSQL install without pgvector.

## Running is asynchronous, always

`POST /api/v1/workflows/{id}/run` writes a queued execution record and returns
`202 Accepted` with the execution ID. It does not run anything, and neither does
the scheduler. A trigger cannot bypass lifecycle, validation or execution-record
rules by having its own path into the engine.

A webhook or an API endpoint takes a shorter way to the same place. Where the
process that receives the request also runs workers and has a place free, it
starts the run itself and spares it the queue. The run is stored as one it has
claimed, `running` and under a lease, so everything below holds for it: if the
process dies, another worker takes it over. A webhook that answers *Immediately*
is stored before it is acknowledged. One that answers from its run is stored
before the first node that may change something, as described under
[Durable or fast](/concepts/api-endpoints/#durable-or-fast). With no place free,
a limit on the tenant's concurrent runs, a delivery that names or signs itself,
or a workflow that may wait, it is queued like the others.

```
   POST /workflows/{id}/run  ─┐
   POST /webhook/{route} (*) ─┼─▶  executions row: status=queued, pinned version
   cron scheduler            ─┘         │
                                        │  worker pool (execution.max_concurrent, default 10)
                                        ▼
                              ClaimNext: status=running, lease_owner, lease_expires_at
                                        │
                                        ▼
                              compile the pinned document  ──▶  IR
                                        │
                                        ▼
                              run nodes in topological order
                                 └─ per node: a node_runs row, then an event
                                        │
                                        ├─ a Wait node suspends ─▶ status=waiting,
                                        │        worker and lease released
                                        │             │
                                        │             └─ resume call, approval
                                        │                decision or deadline
                                        │                ─▶ status=queued, continues
                                        │                   from its checkpoint
                                        ▼
                              status=succeeded | failed | cancelled
                                 └─ terminal event, stream closes
```

(*) when the receiving process does not start it itself.

Nothing here is a message broker. The queue is a table in the same database as
everything else. For most deployments that is one fewer thing to run. It is also
a ceiling worth knowing about before you reach it.

## The claim is a lease, which is what makes it durable

`GORMExecutionStore.ClaimNext` opens one transaction, selects the oldest eligible
row, and then updates it with the eligibility predicate repeated in the `WHERE`
clause. That second statement is a compare-and-set: if another worker claimed the
row between the select and the update, zero rows are affected and this worker
claims nothing rather than trampling the winner. Eligible means either
`status = 'queued'`, or `running` (or `cancelling`) with a `lease_expires_at`
that has already passed.

Queued rows are claimed fairly across tenants. Before it selects, the claim
picks the tenant with the fewest runs in progress (running or cancelling,
top-level only, since an inline sub-workflow run holds its parent's worker), and
the oldest queued run among that tenant's is the candidate; a tie goes to the
tenant whose oldest queued run has waited longest. A row past its lease is
eligible whatever its tenant, oldest first, because its run already holds a
slot. If every queued row of the picked tenant is locked by another worker, the
claim falls back to the oldest eligible row of any tenant, so a claim never
comes back empty while work is waiting. A tenant at its
`limits.maxConcurrentExecutions` is passed over by the same loop.

That second arm is the recovery path. A worker claims its lease for two run
timeouts, with a floor so a short timeout does not make the claim shorter than a
database round trip. It then *renews* the lease by a heartbeat for as long as
the worker is alive. That is what makes the lease mean "this worker is still
here" rather than "this worker was predicted to need this long": a run that is
simply slower than its timeout, or a trace write that lands after it, keeps its
claim instead of being reclaimed underneath itself. If the process dies mid-run
the row becomes eligible again once the renewals stop and the lease expires, and
another worker picks it up. Nothing has to notice the crash; the absence of a
renewed lease is the signal.

Recovery has one consequence worth stating plainly. Each step's row is written
beside the run as the step finishes, so a worker that died mid-run leaves the
rows of an attempt that will not continue, short of the latest ones. `ClaimNext`
deletes that abandoned trace when it reclaims an expired lease, because the
recovered attempt restarts its sequence numbering from zero and its rows would
otherwise match the abandoned ones' keys and be read as duplicates of rows
describing work the new attempt never did. **A recovered execution re-runs from
the beginning**, because the checkpoint that would let it continue belongs to a
suspension and not to a crash; see [the suspension
section](#suspending-to-storage-and-resuming) below. A workflow that performs
non-idempotent side effects can therefore perform them twice if its worker dies
partway. What bounds that is a reclaim count: an execution whose expired lease
has been handed on twice is settled `failed` with the code `execution.crashed`
rather than given to a third worker, so a run that kills its own worker ends as
one failed execution instead of a loop.

Workers poll: `RunOnce` claims and completes at most one execution, and an idle
worker waits for a wake signal. Queueing a run in the same process sends one at
once. A timer sends one as well, up to four times in 100 milliseconds for the
whole pool, which is how a run that another process queued is found.

## Inside one run

The runner schedules a compiled DAG in stable topological order. Nodes inside
one execution do not run in parallel with each other; independent *executions*
run concurrently, one per worker. That is a deliberate trade: it eliminates
race-dependent item concatenation, so the same graph over the same input
produces the same trace every time.

**Only the trigger's part of the graph runs.** A workflow may declare several
trigger roots, such as a webhook beside a nightly schedule, and only one of them
fires on any given run. The runner walks forward over the item channel from the
named trigger, then walks *backwards* from whatever it reached to pick up
attachment providers such as a chat model, a memory or a tool, which sit
upstream of the node they configure. Everything else is not skipped node by
node, it is **absent**. A node fed by both triggers therefore waits only on the
one that fired, instead of deadlocking on the one that did not. A run with no
named trigger runs every root, which is what a manual run means.

**A switched-off node no trigger reaches never runs.** The compiler refuses an
enabled node that no trigger reaches, as disconnected. It accepts a disabled
one, and leaves it out of the checks a running node has to pass: its required
inputs and ports, its tool names, and whether it sits on a loop. No trigger's
walk reaches such a node, and a manual run leaves it out of the graph as well.
An edge out of it therefore never makes the node it feeds wait. A disabled node
that a trigger does reach still runs as a pass-through, and is checked as
before. The n8n importer relies on this for the nodes n8n never ran
([details](/guides/n8n-migration/#nodes-no-trigger-reaches)).

**An untaken branch is recorded, not omitted.** A node no incoming channel
delivered anything to is marked `skipped`, and gets a `node_runs` row saying so.
Recording it as succeeded would make the untaken arm of an `IF` look like one
that ran and happened to produce nothing, and omitting it entirely would make the
execution look as though the branch never existed. The distinction between "did
not run" and "ran and produced nothing" is exactly what someone reading a branch
needs to see.

**A node can run more than once.** A node inside a loop, or downstream of a
fan-out, produces several distinct runs, and `RunIndex` counts them from zero.
That is deliberately separate from `Attempt`, which counts retries of the *same*
run: conflating them would make a retry inside a loop unrepresentable. Both are
persisted on every `node_runs` row alongside a monotonic `Sequence`.

**Loops are declared, not inferred.** A loop is a node whose definition sets
`LoopEntry`, plus the edges that close back onto it. The back edge is hidden from
ordinary scheduling until the loop has actually dispatched a batch. Without
that, a loop node waits forever on its own body, which has not run because the
loop node has not dispatched. Iteration is driven by the loop node's own output
rather than by a counter the scheduler keeps: the node says whether it has more
work by emitting on its `loop` port.

**A transaction is a loop that runs once.** The Database Transaction node hands
its items to its steps on the `loop` port, and the steps end by coming back to it.
Until then the scheduler runs nothing but the steps, so nothing after them can
read a change that may still be taken back. Then the node commits, and emits on
`done`. The open transaction belongs to the running process: no checkpoint holds
one, and a run whose worker died starts again from its beginning. See
[transactions](/guides/transactions/).

**A loop may also pass through a Wait.** That is a poll: ask a service, and
while the answer is not ready, wait and ask again. The Wait is marked as a
reentry point, so the compiler accepts any cycle that runs through it, whether
the back edge is drawn onto the Wait or onto the node before it. A cycle that
skips the Wait is still refused, and so is a poll with a Merge on it: a node
that joins several inputs runs once every branch it joins has run, which in a
loop happens once, so the poll would stop there on its second pass. Each arrival
runs the Wait again as an ordinary node: a timed pause suspends the run and
resumes it from storage, so a poll that waits an hour between tries holds no
worker.

Nothing counts batches here, so one poll may go round at most 100 times in an
execution, a disabled Wait included; the next pass fails the run with a message
that says so. A Loop Over Items outside the poll starts the count again for each
batch, and a Wait that only slows down a Loop Over Items is not counted at all.
A poll that has to go on longer belongs on a Schedule Trigger that checks once
per run. The cap is low because a suspended run keeps every pass it has made.

**A loop may also end through a branch.** Retry a model until its answer
passes a check, or fetch the next page until there is none: the loop goes back
through an If or a Switch, and the condition sends the result out of it. The
compiler accepts such a loop, with no Wait and no Loop Over Items in it, when
one of its nodes has an item output none of whose connections lead back into
the loop: an If whose other branch goes on elsewhere or is left unconnected,
a Switch rule that ends it, an error output wired away. A loop where every
output leads back in, so that only a node returning nothing could end it, is
refused, and so is one with a Merge on it, for the reason a poll with one is.
So is a loop whose only way out is an error output: it would end only by
failing.

Each pass runs the loop's nodes again as ordinary runs, with `$runIndex`
counting up. A node after the loop, a Merge included, reads each loop node's
last pass that produced something; the pass that ends the loop, which sends
nothing back round, is a skipped row in the trace and does not replace it.
Nothing pauses such a loop, so each of its nodes may run at most 100 times in
one execution; the next run fails with a message naming the node. A Loop Over
Items whose body holds the loop starts the count again for each batch, and so
does each pass of a poll around it; a Loop Over Items the loop only feeds does
not. The count is kept across a suspension.

### Failure, retries and tolerance

The **Settings** tab of a node says what happens when it fails. In a document
the same settings are keys of the node's `settings`:

| In the editor | Key | What it does |
| --- | --- | --- |
| Retry on Fail | `retryOnFail` | Tries the node again. Off by default. |
| Maximum Attempts | `maxTries` | All attempts together, 1 to 8. 3 by default. |
| Wait Between Attempts (ms) | `waitBetweenTries` | The pause before the next attempt, up to 300,000. 1,000 by default. |
| Timeout (seconds) | `timeoutSeconds` | How long one attempt may take, up to 86,400. 0, the default, leaves only the run's own limit. |
| On Error | `onError` | What to do when the last attempt failed, below. |
| Always Output Data | `alwaysOutputData` | Puts out one empty item when the node put out none, so the branch after it still runs. |

A value out of range is refused when the workflow is validated. The pause
between attempts is not zero by default on purpose: without one, every attempt
fires inside a millisecond, and one failing request becomes a burst against an
upstream that is already struggling. Each failed attempt is a row of its own in
the run.

**On Error** has three choices:

- **Stop Workflow** (`stopWorkflow`), the default, ends the run as failed.
- **Continue (regular output)** (`continueRegularOutput`) goes on through the
  node's usual output. A failed item leaves as an error item: `error` and
  nothing else. n8n's older `continueOnFail: true` means the same.
- **Continue (using error output)** (`continueErrorOutput`) gives the node an
  extra output, **Error** (port `error`). A failed item leaves there with its own
  fields and `error` beside them, and the items that succeeded go on through the
  usual output.

Both ways of continuing give one error item per failed input item, so downstream
item counts and [paired-item lineage](/concepts/items-and-lineage/) survive the
failure, and a single error item when the node had no input to pair against. The
run ends as `succeeded`, and the node's row as `failed`. A regular output
deliberately does *not* pass the input through unchanged: a downstream node has
to be able to tell a tolerated failure from a success, and identical items would
make that impossible.

To get there, a tolerant node runs one item at a time, so one failing item does
not discard the others. A node whose answer depends on the whole batch is never
split this way. Aggregate, Summarize, Limit, Remove Duplicates, Sort, Respond to
Webhook, the Code nodes, Execute Workflow and their like run as one call and give
the same output whether they continue or not. A failure there belongs to the
whole call. A Wait and a *Send and Wait for Response* pause once for all their
items. The per-item modes (the Code nodes' **Run Once for Each Item**,
Execute Workflow's **Each Item**) still continue past a failed item.

A node whose code failed while running its whole batch as one call (the Code
node in **Run Once for All Items** mode) emits a single error item for that call
instead, as n8n's Code node does, so the node after it runs once; the item
carries no input item's fields. Such a failure is the node's answer and is not
retried. The server failing to run the code at all is an ordinary failure. An
error item's `error` is an object with `message` and `node`, except the Code
node's, which is n8n's text: the message and the line.

An untolerated failure ends the execution. The record's status becomes `failed`
with a structured error carrying a code: `execution.failed`, or
`execution.timeout` if a node reported hitting the deadline, or
`execution.cancelled` if the context was cancelled. If the workflow names an
error workflow, that starts next: see [An error workflow that calls your
backend](/guides/get-notified/#an-error-workflow-that-calls-your-backend).

### Running a finished run again

`POST /api/v1/executions/{id}/retry`, or **Retry** on the run's page, starts a
new run from a finished one's input. It runs the revision that ran then; send
`{"useCurrentRevision": true}`, or pick **Retry with current workflow**, to run
the latest one. The new run starts from the first step under the original's
trigger kind (`manual` for a sub-workflow run, which has no caller this time),
and names the run it repeats in `retryOf`. A run that is queued, running or
waiting is refused with `409`. **Debug in editor**, on the same page, opens the
workflow with that run's outputs pinned instead, so you can work on the step
that failed without calling anything before it again.

### Timeouts and concurrency

`execution.default_timeout` is the budget for one whole run and defaults to two
minutes, but it is a budget rather than a cap on how long a workflow may take: a
workflow can name its own in `settings.executionTimeout` (n8n's own name for it,
in seconds) and its own value wins, clamped to `execution.max_timeout` when the
instance sets a ceiling. A negative value is n8n's "no execution timeout" and
leaves the run bounded only by cancellation, a node's own timeout and the lease;
a workflow that names nothing still gets the default, so the bound is never
absent by accident. The lease length is derived from that timeout (twice it,
with a floor) and then renewed while the worker lives, which is what lets a run
that takes its whole budget keep its claim.

`execution.max_concurrent` sets the size of the worker pool and defaults to 10.
The instance's default, ceiling and pool size are read once at startup; a
workflow's own budget is read from its document when the run is claimed.

## Suspending to storage, and resuming

A `Wait` node does not sleep inside the worker. Any pause longer than zero parks
the execution: the trace produced so far is persisted first, then the wait row is
written and the lease released in one transaction, the record's status becomes
`waiting`, and the worker moves on to the next execution. The row holds the
mode, the node, the deadline, a checkpoint of the exact upstream data the run
was holding, and a single-use resume token. The token's SHA-256 is the lookup
key, so a database dump or a replica discloses no resume capability.

The run is told its own links before it can suspend, so a workflow can compose and
send them itself: `$execution.resumeUrl` for a machine call and
`$execution.approvalUrl` for the human page, plus `$execution.resumeFormUrl` for a
wait that serves a form. They are for the run's next
pause only: in a workflow that pauses twice, a link sent before the first pause
does not end the second, so send that one between the two. **The Wait node sends nothing**: the workflow has to
reference the link (an HTTP node, a Set node, a Webhook node's URL field) for
anyone to receive it. A waiting execution answers `GET /api/v1/executions/{id}`
with both links, and with neither once it is no longer `waiting`.

Other nodes park a run the same way: a [Form
Page](/concepts/webhooks/#multi-page-forms), [Respond to
Chat](/concepts/chat-trigger/#when-nobody-answers) when it waits for a reply,
*Send and Wait for Response* on Gmail, Send Email and Telegram, and [Human
Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs), which holds an AI
Agent's tool call until somebody allows it.

A suspension ends one of three ways.

**A deadline the wait carries itself.** `resume: timeInterval` and
`resume: specificTime` are timer waits: the process arms an exact timer for the
wait's deadline, and the execution is re-queued and continues from its checkpoint
with the suspending node's input passed through as its output. The timer is the
low-latency path; the periodic sweep is the floor under it, which is what settles
a wait whose process died before its deadline (`execution.wait_sweep_interval`,
ten seconds by default, and not switchable off).

**A call to the resume URL.** `resume: webhook` parks the execution until
something posts to `/resume/{token}`. The call is a webhook call, and the Wait
passes on one item shaped like n8n's: `{headers, params, query, body}`, where
`body` is whatever was posted, decoded as a Webhook trigger decodes it (any JSON
value, a form's fields, text), and `{}` when nothing was. A body is never read
as items, even one shaped like `[[{"json": …}]]`. The call takes the Webhook
trigger's body limit (`webhook.max_body_bytes`, `413` past it), and the
`Authorization`, `Proxy-Authorization` and `Cookie` headers reach the item as
`[redacted]`, because on this URL they sign in to KilasFlow itself.

A node pack's [operation that waits](/guides/node-authoring/#an-operation-that-waits-for-the-answer)
parks on the same URL, takes a JSON object only, and passes that object on as its
item, with nothing around it.

`resume: form` with fields of its own parks it until someone submits that form
at `/form-waiting/{token}`, and the submitted fields become the node's output,
one item; with no fields it parks until a human decides at `/approve/{token}`,
the dashboard page that records the decision and calls the same URL on the
decider's behalf. A [multi-page form](/concepts/webhooks/#multi-page-forms)
parks on its Form pages the same way. An approval resumes the run with one item
carrying `{approved, respondedAt, decidedBy, note}`, the shape n8n's own
approval nodes emit, so an imported workflow branches on it unchanged. Both
modes accept n8n's own limit (`limitWaitTime` with `limitType`, `limitAmount`,
`limitUnit` or `limitAt`), which turns the wait into a timer that the same call
can still end early.

**A decision that never arrives.** A call-resumed wait with no limit of its own
gets 24 hours (a [Respond to Chat](/concepts/chat-trigger/#when-nobody-answers)
node that waits for a reply included), and past its deadline it fails the
execution with the code `wait.expired`. That is a named failure, and no
execution is left suspended for ever. A wait whose process died is settled by
the sweep within one interval of the next boot.

A resumed run continues **past** the suspending node rather than re-running it:
the checkpoint carries the completed nodes' outputs, the suspending node
completes with the stored resume output, and sequence numbering continues after
the node runs the suspension already persisted. Cancelling a waiting execution
completes it as `cancelled` at once, because there is no worker left to observe a
cancellation request.

Two things a suspension is not. It is **not available inside a sub-workflow its
caller waits for**: such a child runs inline in its caller, so suspending it would snapshot the parent at
the calling node and re-execute the child's completed nodes on resume, and the
engine refuses it with that explanation rather than doing it. A sub-workflow
[started in the background](#sub-workflows) is a run of its own and may wait. And
it is **not
what happens when a worker dies**: that path has no checkpoint and re-runs from
the beginning, as the lease section above says.

A suspension publishes `execution.waiting`, which is deliberately non-terminal:
`events.Type.Terminal` reports false for it, so a live feed stays open across the
wait instead of closing and making the client reconnect. The event carries the
node, the mode and the deadline. It never carries the token or the payload, both
of which are run data.

## What gets recorded

An execution row carries its status, its trigger kind (`manual`, `webhook`,
`schedule`, `poll`, `hostEvent`, `tool` or `subworkflow`), the trigger node it started from, the parent
execution if it was a sub-workflow call, its input, its output and its error.
Every node invocation gets its own `node_runs` row with that node's full input
and output.

`LeaseOwner` is on both types and is never part of the API. It is an internal
fencing token, and exposing it would publish a detail whose only purpose is to
let a repository refuse a write from a worker whose claim has been taken away.

Redaction is a read-surface guarantee rather than a storage one. A trigger
delivery is stored exactly as it arrived, headers included, because the stored
record *is* the input the run executes on: a workflow reading its own
`headers['x-api-key']`, or a cookie, has to see what the caller sent rather than
a placeholder. The surfaces that serve a record back redact instead; API
responses, the live feed and the inspector pass the payload through
`internal/execution`'s rules, which normalise header names and withhold
credential keys as `[redacted]`. The node-run trace keeps redacting on the way
*in*, so a credential the runtime resolved never lands in a node's stored input
or output. A raw database dump or a backup therefore carries inbound trigger
headers and bodies verbatim, and [the security page](/operate/security/) says
what that asks of an operator.

Listing executions is **keyset-paginated, not offset-paginated**. The cursor pins
the last `(started_at, id)` pair seen, so an execution created while somebody is
paging through history cannot shift rows onto a page they have already read. The
cursor is opaque; treat it as a token to hand back, not a value to construct.

Execution retention exists and is **off by default.** `execution.retention`
deletes a finished execution, with its node runs and its stored binary payloads,
once it has been finished for longer than the configured age. A pruner sweeps
every fifteen minutes, selects by `finished_at` rather than `started_at`, and
never touches a queued, running, cancelling or still-waiting row. On SQLite,
which has one writer, it deletes in batches sized to hold the database for about
50 ms and rests three times as long after each, so clearing a backlog takes a
while and leaves the server answering. The database file does not shrink there:
the space is used again for new runs, and `VACUUM`, with the server stopped,
hands it back to the disk. A workflow can also ask for its own runs not to be
kept at all, which is
[the next section](#which-runs-are-kept) and does not depend on retention. Zero,
the default, means keep everything, so an installation nobody configured keeps
growing; that default is deliberate, because an operator who has never
configured retention must not discover that a new build deleted the history they
were about to debug.

### Which runs are kept

A workflow can say which of its runs are worth keeping, with n8n's four
settings under the names n8n writes them. The Workflow settings dialog in the
editor offers all four, an n8n import carries them and an export writes them
back.

| Setting | Values | Absent or `"DEFAULT"` |
| --- | --- | --- |
| `saveDataErrorExecution` | `"all"` or `"none"`: keep a run that failed, was cancelled or crashed | keep |
| `saveDataSuccessExecution` | `"all"` or `"none"`: keep a run that succeeded | keep |
| `saveManualExecutions` | `true` or `false`: keep a manual run, whatever its outcome | keep |
| `saveExecutionProgress` | `true` or `false`: write each node's row as the node finishes | write as it finishes |

The rules are n8n's. A manual run (the editor's, the CLI's `run`, the API's run
operations, a test run) is decided by `saveManualExecutions` alone, and the
success and error settings do not touch it. Every other run, a retry included,
follows the success setting when it succeeds and the error setting otherwise. A
sub-workflow run and an error workflow's run follow their own workflow's
settings, not the caller's. The compiler refuses any other value (`"None "` is
read as `"none"`, but `"off"` or the string `"false"` is an error naming the
setting), so a typo is caught at activation rather than read as "keep
everything". There is no instance-wide switch: a workflow that sets nothing
keeps every run, as every workflow did before the settings existed.

**A run that is not kept is still a run.** It executes and is stored exactly
like any other, so everything that reads it while it runs or as it ends works
unchanged: the editor's live view, a Respond to Webhook or last-node answer,
the items a sub-workflow hands its caller, the error workflow's payload, the
outbound notification and the usage ledger. Only once it has ended is it
scheduled for deletion, five minutes after it finished, and a sweep that runs
every minute on every process deletes it through the same path retention
uses: its stored binary payloads first, then the row with its node runs, wait
and plan. The five minutes are for the readers that come for a run after it
ends: `kilasflow run --wait` polling the record, the editor fetching the trace
when its live feed reports the end, a webhook boundary in another process
answering from storage, a person retrying a failure from its page. Each of them
works on a run that is not kept for as long as it would need to on one that is.

The whole row is deleted rather than kept as a stub, because nothing needs the
stub: the run is metered into the usage ledger and its notification is queued
in the same transaction that ends it, so **usage still counts a run that was
not kept**, and the outbound notification is still delivered. A stub in
history would also contradict the setting, which says not to keep the run.

**A waiting run is never deleted**, whatever the settings say: its stored
checkpoint is what the resume continues from, so the decision is taken when it
finally ends: resumed to an outcome, cancelled, or expired. For the same reason
`saveExecutionProgress: false` still writes the rows a wait parks on. Otherwise
it keeps node rows out of storage until the run ends, as n8n does, while the
live feed still reports each node as it finishes, once. On PostgreSQL with more
than one process the rows are how another process's live view and webhook
boundary see the run, so there progress is written as it happens whatever the
setting says.

Workflow *version* history has its own machinery: `history.retention` and
`history.max_versions` prune old revisions, and the count bound is applied inside
the same transaction that created the revision which broke it rather than by a
sweep that runs later. Both default to zero, meaning unbounded, so they only help
once an operator sets them.

Even then the bound is a target rather than a guarantee, because some revisions
are protected from pruning: the published version, the newest revision, and any
version an execution or a webhook binding still points at. The execution pin is
required: `executions.workflow_version_id` is `ON DELETE RESTRICT`, so deleting
one would fail the whole statement. A workflow whose old revisions are all
pinned by executions therefore stays above `history.max_versions` for as long as
those executions exist. On a default install that is indefinitely, because
nothing prunes them.

### Custom execution data

A run can tag itself. The **Execution Data** node (`kilasflow.executionData`,
n8n's "save custom execution data") saves key/value pairs on the execution it
runs in, such as the customer, order or ticket the run was for. You can then
search the history by what the run was *about* rather than by when it started.
It is the tool for a SaaS host that runs one workflow for many of its own
customers and needs to answer "show me every run for customer `c42`".

The node passes its items through unchanged. Every row's key and value are
resolved against every item, so a value can be an expression such as
`{{ $json.orderId }}`; when several items set one key, the last item's value is
the one saved. A later Execution Data node in the same run adds to what is
there and overwrites a key it sets again. The pairs are written to the database
the moment the node runs, so they stay on a run that a later node fails, and on
one that waits.

The limits are n8n's:

| | Limit | What happens past it |
| --- | --- | --- |
| Pairs per execution | 10 | The node that would save an eleventh key fails. One node with more than 10 rows fails validation. |
| Key | 1 to 50 characters from `A-Z`, `a-z`, `0-9` and `_` | A key written as text is a validation error; a key an expression resolves to fails the node. |
| Value | 255 characters | Cut to 255 characters. A value written as text that is longer is a validation error. |

A value is text: a number or a boolean is saved as its literal (`12.5`,
`true`), a missing value as empty text, and an object or a list fails the node,
because it has no one text a filter could match. A value under a key that names
a secret (`token`, `password`, `apiKey` and the rest of [`internal/execution`'s
rules](#what-gets-recorded)) is stored as `[redacted]`.

The pairs come back as `customData` on `GET /executions/{id}` and on every row
of `GET /executions`, and `GET /executions` filters by them with a repeatable
`customData` parameter:

```bash
# Runs tagged orderId=A-7
auth="Authorization: Bearer $KILASFLOW_TOKEN"
curl -G "$KILASFLOW_HOST/api/v1/executions" -H "$auth" --data-urlencode 'customData=orderId=A-7'

# Runs for customer c42 that saved any orderId at all
curl -G "$KILASFLOW_HOST/api/v1/executions" -H "$auth" \
  --data-urlencode 'customData=customer=c42' --data-urlencode 'customData=orderId'
```

Each condition is `key=value` for that exact value or a bare `key` for any
value; everything after the first `=` is the value, so a value may itself hold
`=`. Several conditions must all match, at most 10 of them, and keys and values
compare exactly, case included. A condition no saved pair could match (a key
outside the alphabet above, a value longer than 255 characters) is refused with
`422`, located at `query.customData[i]`, rather than answered with an empty
page. The filter combines with the others (`workflowId`, `status`,
`startedAfter`…) and is always scoped to the caller's tenant; an embed session
or scoped key bound to one workflow still has to name that workflow, as for any
listing. The SDK's `listExecutions` takes the same filter as
`customData: { orderId: 'A-7', customer: true }`.

In the dashboard the pairs show as chips on each row of the executions list and
on the run's page, where each chip links to the other runs tagged with it, and
the list's **Custom data** field takes one condition in the same `key=value`
form.

The pairs are stored one row per key in `execution_custom_data`, indexed by
tenant, key and value, and they go with their execution: a delete, a retention
prune, a run a workflow says not to keep, and a tenant purge all remove them.

Two differences from n8n, both refusals where n8n is silent: n8n drops an
eleventh key without a word and cuts a long or badly formed key, where
KilasFlow fails the node, because a run that silently lost the customer it was
tagged with cannot be found again. And the pairs are not readable from inside
the run: `$execution.customData` is not an expression here, so a workflow that
reads back what it saved in a Code node does not carry.

## The event stream

`GET /api/v1/executions/{id}/events` is a server-sent event stream fed by an
in-process broker. Events carry a monotonic per-execution ID, so a browser that
reconnects sends `Last-Event-ID` and resumes rather than restarting; a bounded
history is retained per execution to make that replay possible. The stream
closes after a terminal event (`execution.completed`, `execution.failed` or
`execution.cancelled`), which is what lets a client stop reconnecting.

Delivery is best effort by design. The durable execution and node-run records are
the source of truth, and a run must succeed whether or not anyone is watching, so
nothing on this channel can block or fail a workflow. A subscriber that cannot
keep up has events dropped rather than stalling the run.

The vocabulary in `internal/events` has nine names:

| Event | Emitted today? |
| --- | --- |
| `execution.started` | yes, when a worker claims and begins a run |
| `execution.completed` | yes, terminal |
| `execution.failed` | yes, terminal |
| `execution.cancelled` | yes, terminal |
| `node.completed` | yes, after the node run is durable |
| `node.failed` | yes, after the node run is durable |
| `node.started` | yes, as the node begins; it carries no data yet |
| `node.output` | **no, it is declared and typed but never published** |
| `workflow.saved` | **no, it is declared and typed but never published** |

The two that are never published are real entries in the contract and in the
OpenAPI document, because the SSE registration binds one Go type per event name
so the specification can name each one. No code path emits them. Do not build a
client that waits for them.

A node event is published only after that node's run is durable, so a subscriber
can never observe a state the record does not already carry. A workflow with
`saveExecutionProgress: false` gives that up: its rows follow when the run ends.
There are two more exceptions: `node.started`, which only says that a node is running, and nested
progress from inside a long-running node, which is published as it happens
and therefore carries no state a consumer may treat as authoritative. The AI
agent node uses this to report its model turns and tool calls, which arrive on
the same stream under eleven further names: `ai.model.started`, `ai.model.delta`,
`ai.model.completed`, `ai.model.failed`, `ai.tool.started`, `ai.tool.completed`, `ai.tool.failed`,
`ai.tool.waiting`, `ai.tool.progress`, `ai.agent.completed` and `ai.agent.failed`. A JavaScript Code node reports what
its code printed as `code.console`, which is also kept on the node's run record.
Together with `execution.waiting` from the suspension section above and
`webhook.response`, each of them reaches the stream as a named frame, so an
`EventSource` listener for the name receives it. A name added later, before a
client knows it, is sent under the fallback name `execution.event`, with its
real name in the payload's `type`. Nothing is ever sent unnamed, and a client
must still tolerate a name it does not recognise.

### The AI call log

The `ai.*` events are live only, but what they describe is kept. Each one
carries a `call`: one half of a call-log entry, published when a model call or a
tool call starts and again when it ends. The runner merges the halves by `id`
and writes the result with the node's own run, where
`GET /api/v1/executions/{id}` returns it as `aiLog` on that node run. The
execution page shows it in the AI logs panel under the canvas, and the editor
in the Logs column of the dock under its canvas, beside the test chat when the
workflow starts with a Chat Trigger.

An entry is a model call or a tool call:

| Field | Meaning |
|---|---|
| `id`, `parentId` | A tool call names the model call that asked for it. A model call a tool made itself names that tool call. |
| `kind`, `name` | `model` or `tool`, and the model's or the tool's name. `source` is the node that provides a tool. |
| `item`, `iteration` | The input item the call was made for, and the turn of the agent's loop or the attempt of a chain's answer. A node that tolerates failures runs once per item; its calls still name the item's place in the node's input, not position 0. |
| `purpose` | Why a model call was made: `step` for a turn of an agent's loop, `answer` for the call that asks for an item's answer, `repair` for a call that asks again because the answer did not match the output schema. Absent on a tool call and on a model call a tool made. Two calls to the same model for the same item differ here, and in `iteration`. |
| `status`, `startedAt`, `durationMs` | `running`, `completed` or `failed`. |
| `messages`, `previousMessages` | A model call lists the messages it added to the conversation. `previousMessages` earlier ones were sent too and are on the calls before it. |
| `response`, `usage`, `finishReason` | The model's answer, its token counts where the provider reported them, and why it stopped. |
| `input`, `output`, `error` | A tool call's arguments and what it returned, or the failure the model was told about. |
| `truncated` | The fields that were cut, each with its original size in bytes. |

The log is bounded, because a model decides how much is in it:

- A text field keeps its first 8 KiB.
- A node run keeps at most 512 KiB of call content. A call made after that is
  still listed with its name, status, duration and token counts, and
  `truncated.entry` says how much was left out.
- A node run keeps at most 1,000 calls. `droppedEntries` counts the rest.

It holds no secrets and no binary data. Request headers are never recorded. The
values of the credentials the node resolved are replaced with `[redacted]`
wherever they appear, including in a prompt or a tool input, and a value under a
credential-like key such as `apiKey` is redacted as it is everywhere else in a
node run. Images sent to a model are a count on the message. One limit: a live
event published before a tool resolves its own credential cannot be scrubbed of
that credential's value, so the stored log is scrubbed again when the node
finishes.

The log is a column of the node run. It is read with the same scope as the
execution, confined the same way for an embed session, and deleted with the
execution by retention, by an explicit delete and by a tenant purge.

Every node that calls a model keeps one: the AI Agent, the Basic LLM Chain,
the five specialised chains (Information Extractor, Text Classifier,
Summarization, Question and Answer, Sentiment Analysis) and the provider app
nodes (OpenAI, Google Gemini). Usage metering counts model calls and tokens
from these logs. What an AI Agent Tool does is in the log of the node that
called it, under the tool call that started it, and an MCP Server Trigger keeps
the same log for the tools it runs. An audio transcription is not a chat call,
so it is not logged and its provider reports no tokens to meter.

## Test runs

A run queued with `test: true` is a test run: every request a node pack makes
for it carries `X-KilasFlow-Execution-Test: true`, and `$execution.test` reads
true in an expression. The mark is stored with the run, so a retry of it, a sub-workflow run it
calls, the error workflow it starts and its own resume after a wait are test
runs too. What a test run may do is the host API's decision, not the engine's;
see [Test runs and the dry-run contract](/guides/test-runs/).

## Sub-workflows

An Execute Workflow node runs another workflow of the same tenant, resolved
inside the calling execution's tenant scope, so an ID from another tenant does
not exist. The called workflow must be active: its active revision is the one
that runs.

The node's *Mode* says what the caller does meanwhile:

- **Wait for the sub-workflow to finish** goes on with its items.
- **Wait, and continue without its output** goes on with the caller's own items.
- **Start it in the background and continue at once** queues it as a run of its
  own. The caller goes on with its own items and never learns how the run ended:
  a failure shows on that run, and starts that workflow's error workflow. The
  run says which run started it (the link leads nowhere when that run was not
  kept), takes a worker and one of the tenant's slots when one is free, may
  wait, and survives a crash or a restart like any other. Once the tenant has
  [`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)
  runs waiting, the node fails instead of queueing more. A node that runs again
  in the same execution, because the server died or because *Retry on Fail* is
  on, does not queue what it already queued; a retry of the whole execution does.

A child that is waited for runs **inline in the caller's goroutine**, holding the
parent's worker slot.

Recursion is refused by a call *stack*, checked before a depth counter rather
than instead of one. The stack refuses the second A in A→B→A immediately and
names the cycle in the error; a counter alone would let that run all the way to
the limit and spend the whole budget before failing, then report only that a
number was exceeded. The counter is still there behind it
(`MaxWorkflowCallDepth` is 16) because a chain of sixteen *distinct* workflows
is a runaway too, and every level of it holds the caller's goroutine.

## What this model does not do yet

**A suspension has ceilings.** A single wait is refused past seven days: a wait
that cannot resolve is a leak, so the node fails at composition time with the
limit named rather than parking an execution nobody will resume. A wait that
resumes on a call and is never called fails by name (`wait.expired`) at its own
deadline, which is 24 hours when the node names none. And a wait inside a
sub-workflow whose caller waits for it is refused outright, because that child
runs inline in its caller. The
mechanism these are the edges of is in [Suspending to storage, and
resuming](#suspending-to-storage-and-resuming).

**Scheduling is single-process.** The cron scheduler claims due rows
transactionally, so a second instance will not double-fire, but distributed
scheduling is not designed.

**Crash recovery is a restart, not a resume.** A reclaimed execution re-runs from
the beginning rather than from the last completed node, so a non-idempotent node
can perform its side effect twice; the reclaim cap of two hand-offs stops a
repeatedly crashing execution from being re-run for ever, settling it `failed`
instead. See the lease section above.

## API operations

`POST /workflows/{id}/run`, `POST /workflows/{id}/run-draft`, `GET /executions`,
`GET /executions/{id}`, `GET /executions/{id}/document`,
`GET /executions/{id}/binary/{binaryId}`, `GET /executions/{id}/events`,
`POST /executions/{id}/cancel`, `POST /executions/{id}/retry`,
`POST /executions/{id}/chat-reply`, `DELETE /executions/{id}`. A waiting
execution's `GET` also carries its `resumeUrl`, plus `approvalUrl` when it waits
on an approval, `resumeAt` when it waits on a timer or on a chat question
with a limit, `waitingChatMessage` when a chat question is open, and
`waitingQuestion` when somebody has to decide or reply. The `/resume/{token}` and `/approve/{token}` paths live beside
`/webhook` rather than under the API prefix, and are the same links the run can
compose for itself as `$execution.resumeUrl` and `$execution.approvalUrl`. An
embed session and a [scoped key](/operate/tenants/#scoped-api-keys), which may
answer no such wait, read the execution without the two links. Cancelling a
waiting execution records the node it waited on as `cancelled`. See the [HTTP
API reference](/reference/api/) for the full surface, and a running server's own
`/docs` for the instance you are talking to.

## Source

`internal/engine/runner.go` (the run loop, branch pruning, loops, retries),
`internal/engine/service.go` (the worker pool, the lease heartbeat, the run
budget, event publication, sub-workflow calls), `internal/engine/wait_service.go`
(suspension, resume, the wait sweep), `internal/repository/waits.go` (the wait
row and its checkpoint), `internal/repository/executions.go` (`ClaimNext` and the
lease), `internal/repository/execution_retention.go` (the execution pruner),
`internal/repository/execution_unsaved.go` and `internal/engine/execution_saving.go`
(runs a workflow says not to keep),
`internal/workflow/compiler.go` (validation and the IR),
`internal/execution/records.go` (what is persisted), `nodes/execution_data.go`
and `internal/repository/execution_custom_data.go` (custom execution data),
`internal/events/events.go` (the event contract and the broker).
