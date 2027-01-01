---
title: How a run works
description: What a run does from the moment it starts, when it waits, fails or is lost in a crash, and what is kept of it afterwards.
sidebar:
  order: 2
---

Each time a workflow starts, KilasFlow makes a **run**, which the API calls an
execution. Runs wait in a queue in the database until a worker takes them. The worker
runs one node after another and records what went into and came out of each.

| Status | What it means |
| --- | --- |
| `queued` | It waits for a free worker. |
| `running` | A worker runs it. |
| `waiting` | It is saved until a time, a call or a person's answer. It holds no worker. |
| `succeeded`, `failed`, `cancelled` | It has ended. |

:::caution[A crash starts a run again from the first step]
If the server dies during a run, another worker repeats the whole run [within about a
minute](/operate/deployment/#stopping-a-process). A node that sent
a mail or charged a card can do it twice. Where the service takes an idempotency key,
build one from `{{ $execution.id }}`, which stays the same. This goes for every run under way, and
those that [wait for another service](#timeouts-and-concurrency) can be many more than the server has
places. After two such restarts the run fails with `execution.crashed`. A webhook run that had only
computed or read may be [lost instead](#when-a-run-is-saved).
:::

A run that was `waiting` during a crash is not repeated. It goes on where it stopped. If the
server dies after the wait, the run repeats from the wait, with two restarts of its own.

## Which version runs

Every save adds a version. A run keeps the version it started with, so editing a workflow
does not change runs in progress.

| How it starts | Version |
| --- | --- |
| A trigger, or another workflow | The **published** one |
| `POST /api/v1/workflows/{id}/run` | The latest saved one, active or not |
| **Execute** in the editor, or `POST /api/v1/workflows/{id}/run-draft` | The document you send, saved with the run only |

The run call answers `202` with the execution's id before the work is done. To run a draft, a
scoped key or an embed session needs `workflow:write` as well as `workflow:run`.

### Pinned data and partial runs

**Only a manual run uses [pinned outputs](/guides/test-and-debug/#pin-an-output)**
(`pinData`). Runs from a trigger ignore them.

A manual run can stop at one node. Send its id as `destinationNodeId` to run it and what it
needs, or add `destinationMode: "exclusive"` to stop just before it. Nodes above take their
output from your last manual run if nothing changed. Nodes with data table rows, files or
redacted values always run again.

## When a workflow is refused

A workflow is checked before it runs, and when you activate it. A refusal names the node and
one of these codes:

| Code | What is wrong |
| --- | --- |
| `node.unknown_type`, `node.unknown_version` | This server does not have the node, or not that version of it. |
| `node.not_available` | Your workspace may not use the node. |
| `port.unknown`, `port.incompatible`, `port.node_not_allowed` | A connection goes to an input that does not exist, or does not take it. |
| `port.full` | The input takes no more connections. |
| `port.required` | An input that needs a connection has none. |
| `config.required` | A field that must be filled in is empty. |
| `config.invalid` | A field has a value the node does not take. |
| `workflow.invalid_topology` | The workflow is empty, a node is not connected to a trigger, a connection has no node at its end, or a [loop](#loops) has no way out. A switched-off node may stand alone. |

What an item lacks shows only during the run, which then fails at that node: `item 1 carries
no text to embed`.

## Inside one run

Nodes run one at a time, and different runs go on beside each other.

- **Only the part behind the trigger that fired runs.** With a webhook and a schedule in one
  workflow, a Merge waits for the branches of that one trigger.
- **A node with several inputs**, such as a Merge, waits for its branches and runs once. A
  branch that was not taken does not hold it up. Inside a Loop Over Items it runs once for
  each batch.
- **A branch not taken** is recorded as `skipped`. A node that gets no items does not run.
- **A switched-off node** passes its items on.

### Loops

A loop goes back to an earlier node. It must pass through one of these:

| Through | Use it to | Most passes in a run |
| --- | --- | --- |
| **Loop Over Items** | Work through a list in batches | 10,000, or the node's *Maximum iterations* |
| **Wait** | Ask a service again until it is ready | 100 |
| **IF** or **Switch** with a branch that leaves the loop | Repeat until a check passes, or fetch the next page | 100 for each node |
| **Database Transaction** | [Save several database steps together](/guides/transactions/) | 100 |

The next pass after the limit fails the run. Inside a Loop Over Items the count starts again
with each batch. To check something for longer, use a Schedule trigger that checks once in
each run.

A Loop Over Items hands out the next batch when all branches that lead back to it are done.
When a batch does not come back, because a Filter dropped its items for example, the loop stops
there. `done` does not run, and neither does a Merge that waits for it. Turn on *Always output
data* on that step to keep the loop going.

Any step can read how far a Loop Over Items is, in an expression or in code, as
`{{ $('Loop Over Items').context.noItemsLeft }}`:

| `.context` | What it says |
| --- | --- |
| `currentRunIndex` | The batch it is on, from 0 |
| `maxRunIndex` | How many batches there are |
| `noItemsLeft` | `true` from the last batch on |
| `done` | `true` once it gave its items to `done` |

With a batch size of 1, `{{ $('Answer').item.json.text }}` reads what the step *Answer* of the loop gave
in the round before.

A **Merge** cannot be part of a loop through Wait or IF. An error output alone does not count
as a way out. After the loop, a node reads each loop node's last pass that gave something.

A step that two branches lead to on one input runs once for each of them. A Merge further on gets
what all of those runs put out.

### Failure, retries and tolerance

A node's **Settings** tab says what happens when it fails. In JSON these are keys of the
node's `settings`:

| In the editor | Key | What it does |
| --- | --- | --- |
| Retry on fail | `retryOnFail` | Tries the node again. Off by default. |
| Maximum attempts | `maxTries` | All attempts together, 1 to 8. 3 by default. |
| Wait between attempts (ms) | `waitBetweenTries` | The pause before the next attempt, up to 300,000. 1,000 by default. |
| Timeout (seconds) | `timeoutSeconds` | How long one attempt may take, up to 86,400. 0, the default, leaves only the run's own limit. |
| On error | `onError` | What to do when the last attempt failed, below. |
| Always output data | `alwaysOutputData` | Puts out one empty item when the node put out none, so the branch after it still runs. |
| Results as before 0.2.0 | `resultsBefore020` | Only on steps saved before 0.2.0 whose results changed since. Its text says what the step still does. Switch it off for the results of a new step. |

| On error | What happens |
| --- | --- |
| **Stop workflow** (`stopWorkflow`, the default) | The run ends as `failed`, and its [error workflow](/guides/get-notified/#an-error-workflow-that-calls-your-backend) starts. |
| **Continue (regular output)** (`continueRegularOutput`) | A failed item leaves by the usual output with only an `error` field. |
| **Continue (using error output)** (`continueErrorOutput`) | A failed item leaves by an extra **Error** output (port `error`), with its own fields and `error`. The others go on as usual. |

With **Continue (regular output)**, an item that a step could not check is no match: an IF sends
it to `false` and a Switch to its fallback, if it has one. Filter and Remove Duplicates leave it
out, and a Compare Datasets that failed puts out nothing.

When a node continues, one failing item does not stop the others, and the run ends as
`succeeded`. `error` has a `message` and the `node`. For a Code node it is text with the
message and the line.

Some nodes work on all items in one call, such as Aggregate, Sort, Execute Sub-workflow and Code
in **Run Once for All Items** mode. There a failure is one for the whole call. On the **Error** output its item has
the fields of the first input item, whichever of them was the cause. A Code node in
that mode is not tried again when its own code failed.

With **Stop workflow**, a second try starts at the first item again. An HTTP Request or Send Email
with five items that fails on the last one sends the first four once more. With one of the
**Continue** choices each item is tried by itself, and what went out is not sent twice.

A step that sends a `POST`, `PUT`, `PATCH` or `DELETE` can fail with `EOF` or `connection reset by
peer` when the service closes the connection just then. KilasFlow closes an unused connection after
4 seconds, before most services do. It does not send such a request again by itself, because the
service may have carried it out. If the service closes sooner and can take the same request twice,
turn on **Retry on fail**. KilasFlow does send a request again when it has an `Idempotency-Key`
header.

A run that fails has a code: `execution.failed`, `execution.timeout` or
`execution.cancelled`.

### When a step finds nothing

A search, a *Select* or an HTTP Request that answers with an empty list puts out no item, and its
branch ends there. Turn on *Always output data* if the next step should run anyway.

Up to 0.1.0, HTTP Request, Gmail and Google Drive put out one empty item, and the *Select* of
PostgreSQL and MySQL put out `{"rowsAffected": 0}`. Steps saved before 0.2.0 still do. Their
**Settings** tab shows *Results as before 0.2.0*. Switch it off, and the branch ends there too. Over the API, send
`"resultsBefore020": false`: a step that leaves the key out keeps its old results.

### Running a finished run again

**Retry** on the run's page, or `POST /api/v1/executions/{id}/retry`, starts a new run with
the same input and the same version. Send `{"useCurrentRevision": true}` for the latest saved
version. The new run starts at the first node and names the old one in `retryOf`. A run that
has not ended cannot be retried (`409`).

A Remove Duplicates step that compares with earlier runs lets through again what it let through
in the run you retry, unless that run succeeded. The same holds for a run that a crash starts
again.

### Timeouts and concurrency

| Setting | Default | What it limits |
| --- | --- | --- |
| [`execution.default_timeout`](/operate/configuration-reference/#executiondefault_timeout) | 2 minutes | One run, unless its workflow has a limit of its own. Waiting does not count. |
| `settings.executionTimeout` in the workflow | none | The same, in seconds. A negative number means no limit. |
| [`execution.max_timeout`](/operate/configuration-reference/#executionmax_timeout) | 1 hour | The longest limit a workflow can choose |
| [`execution.max_concurrent`](/operate/configuration-reference/#executionmax_concurrent) | 10, or 4 in a [container below 128 MiB](/operate/deployment/#small-pods) | Runs that work at the same time in one server process |

Change the workflow's limit under **Execution timeout** in **Workflow settings**. The server
reads its own settings at start.

A sub-workflow that another one waits for ends at its own limit, or with the workflow that
called it, whichever comes first.

A run with little data that waits for a service leaves its place to the next one after a moment, so
slow services do not hold up other workflows. That goes for HTTP Request, AI models, mail and the app
steps. One server process has several hundred such runs under way at most, and fewer with little
memory. These keep their place: databases, scripts, everything inside a transaction, and a step that
writes to a Google Sheets or Excel file, which one run does at a time. If you set `execution.max_concurrent` yourself, runs
that wait count as well. Set it if a service of yours cannot take many calls at once.

When runs queue, the tenant with the fewest runs in progress goes next, and its oldest run
first. Once long runs have had all places for a second, a tenant with none at work gets one
place beside them, unless there are fewer than four or you set `execution.max_concurrent`. On a
busy server, small runs go [before older ones with much data](/operate/limits/#runs-with-much-data).
A run whose caller waits for the answer goes before older ones of its tenant that nobody waits for,
every other time. One with much data does so only after a minute. This works in a process that takes
the requests and runs workflows too, which is the default. An operator can [limit a tenant's concurrent runs](/operate/tenants/#tenant-settings).

## Suspending to storage, and resuming

A **Wait** node saves the run and frees its worker, so a run can wait for days and through
restarts. So do [Form Page](/concepts/webhooks/#multi-page-forms), [Send and
wait](/concepts/webhooks/#send-and-wait), [Respond to
Chat](/concepts/chat-trigger/#waiting-for-the-visitors-reply) when it waits, and [Human
Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs).

| Wait node, *Resume* | It goes on when | Its output |
| --- | --- | --- |
| **After a time interval**, **At a specified time** | the time comes | The items it got |
| **On webhook call** | something calls `$execution.resumeUrl` with the *HTTP method* you chose, `POST` by default | `{headers, params, query, body}` |
| **On form submitted**, with fields | somebody submits the form at `$execution.resumeFormUrl` | The fields |
| **On form submitted**, without fields | somebody decides at `$execution.approvalUrl` | `{approved, respondedAt, decidedBy, note}` |

**The Wait node sends nothing.** Put a node before it that sends the link. [Ask a person and
wait](/guides/ask-a-person/) has an example. The links need `server.public_url`, or they have
no host.

- **How long:** seven days at most. A wait for a call or a person ends after 24 hours if you
  set no *Limit wait time*, and the run fails with `wait.expired`. At a limit you set, the run
  goes on with the items it had.
- **A link works once, and for the next pause only.** In a workflow that pauses twice, send the
  second link between the two pauses. A second call gets `409`, as does a call
  after the run was cancelled. A call after the deadline gets `410`, and an embed session `403`. **Whoever has the link can answer.**
- **A link for a click** needs *HTTP method* **GET**. Mail programs, chat apps and virus scanners
  open links to preview them, and that ends the wait too. Whoever clicks it reads a short page that
  says it was received; a program gets JSON. A person's answer is safer on a form
  (`resumeFormUrl`) or the approval page, where only the button counts. Another method than the
  one you chose gets `405`, and the run waits on. `HEAD` and `OPTIONS` never end a wait.
- **The posted body** may be as large as a webhook's. Credential headers such as
  `Authorization` and `Cookie` arrive as `[redacted]`.
- **After a restart** a wait that ended meanwhile is picked up within 10 seconds
  ([`execution.wait_sweep_interval`](/operate/configuration-reference/#executionwait_sweep_interval)).
- **A workflow that another one waits for** cannot wait. [Start it in the
  background](#sub-workflows) instead.

`GET /api/v1/executions/{id}` shows `resumeUrl` with its `resumeMethod`, and `approvalUrl`, while the run waits, but not
to an embed session or a [scoped key](/operate/tenants/#scoped-api-keys). `resumeAt` has the
time a timer or your limit ends. `waitingQuestion` and `waitingChatMessage` have the open question.
`GET` on `resumeUrl` with `/info` after it shows the kind of wait and when it expires, and never ends the wait.

## Sub-workflows

An **Execute Sub-workflow** node runs another workflow of your workspace. That workflow must be
active, and its published version runs. *Mode* says what the caller does meanwhile:

| Mode | What the caller does |
| --- | --- |
| **Wait for the sub-workflow to finish** | Goes on with the sub-workflow's items. |
| **Wait, and continue without its output** | Goes on with its own items. |
| **Start it in the background and continue at once** | Goes on with its own items, and never learns how the other run ended. |

The files on the items go along, and the ones that the sub-workflow returns come back. Each
run keeps its own, so you can delete one and still open the files of the other.

A background run is a run of its own: it may wait, and a failure starts its own error workflow.
The node fails when the tenant already has
[`execution.max_queued_per_tenant`](/operate/configuration-reference/#executionmax_queued_per_tenant)
runs waiting, 10,000 by default. If the server restarts the caller, the background run is not
started twice. A retry of the whole caller starts it again.

If the server dies while the caller waits, the caller begins again and starts the sub-workflow
again, as another run. The first one ends as `cancelled`, with the code `execution.crashed`.

A workflow that calls itself, also through others, is refused. A chain may be 16 workflows
deep.

## What gets recorded

A run has its status, input, output, error, and what started it: `manual`, `webhook`,
`schedule`, `poll`, `queue`, `hostEvent`, `tool` or `subworkflow`. Each node has its own record with
its input and output.

The API and the editor show credentials as `[redacted]`. **The database and its backups hold
what a caller sent to a trigger as it arrived**, headers included. See
[Security](/operate/security/).

**Runs are kept for good by default**, except that a new server on SQLite [deletes the oldest ones
when its disk runs low](/operate/deployment/#logs-and-stored-runs). Set
[`execution.retention`](/operate/configuration-reference/#executionretention) to delete them,
with their files, once they have been finished that long, or
[`execution.retention_runs`](/operate/configuration-reference/#executionretention_runs) to keep
only the newest ones. A run that waits is never deleted. An SQLite file does not shrink by
itself: stop the server and run `VACUUM`.

Versions are kept for good too, unless you set `history.retention` or `history.max_versions`.
The published version, the newest one and any version a stored run used always stay.

### When a run is saved

Runs from a schedule, the editor or the run API are saved before they start. So is a webhook
that answers **Immediately**. A webhook that waits for its workflow's answer, and an API Endpoint left on
*Automatic*, start at once and are saved later:

| The workflow | The run is saved |
| --- | --- |
| Only computes or reads, for example with Edit Fields, IF or a plain `SELECT` | After the answer, usually within 0.2 seconds |
| Calls another service, sends or writes something | Before the first node that does, and before an answer that leaves such a node to run |
| Takes longer than a second | After its first second, if it was not saved before |

If the server is killed before a run is saved, the history does not show it. A normal stop saves
everything first.

A webhook that answers at once is always saved first. On a busy server its run then waits in the
server's memory for its turn, or in the database if it came with much data or memory is short. If the
server is killed meanwhile, the run is not lost: it starts about a minute later.

To save every run before it is answered, use an [API
Endpoint](/concepts/api-endpoints/#durable-or-fast) and set *Execution* to **Durable**. The
Webhook node has no such option. A delivery with a signature or an ID of its own is always saved
before it starts.

### Which runs are kept

A workflow can keep fewer of its runs. **Workflow settings** has these four, and an n8n import
brings them along:

| Setting | Values | What it decides |
| --- | --- | --- |
| `saveDataSuccessExecution` | `"all"`, `"none"` | Runs that succeeded |
| `saveDataErrorExecution` | `"all"`, `"none"` | Runs that failed, were cancelled or crashed |
| `saveManualExecutions` | `true`, `false` | Manual runs, whatever their outcome |
| `saveExecutionProgress` | `true`, `false` | `false` saves the nodes when the run ends, not one by one |

Without a value, or with `"DEFAULT"`, everything is kept. A sub-workflow and an error workflow
follow their own settings.

A run that is not kept is deleted five minutes after it ended. Until then you can read and
retry it. It still counts as usage, and its notification is still sent.

### Custom execution data

Labels on a run, such as an order or a customer, tell you in the run history what the run was
about, and find it again. They come from two places:

- The **Execution Data** node (`kilasflow.executionData`) saves them while the workflow runs.
  The items pass through unchanged. If several items set one key, the last one counts.
- Your app sends them as `customData` when it [publishes an
  event](/guides/trigger-workflows/#publish-a-host-event) or [calls a
  tool](/guides/agent-tools/). Every run it starts carries them, and
  so does a retry. A node that sets the same key replaces the value on that one run. A wrong key
  is a `422`.

| | Limit | Past it |
| --- | --- | --- |
| Labels on a run, from both | 10 | The node fails. |
| Key | 1 to 50 characters from `A-Z`, `a-z`, `0-9` and `_` | The node fails. |
| Value | 255 characters | It is cut. An object or a list fails the node. |

A key that names a secret, such as `token` or `password`, has its value stored as `[redacted]`.
Labels are deleted with their run. Everyone who may see the run sees them, users of an embedded
run list included, so put in a name only if they may read it.

On the **Executions** page, type `orderId=A-7` under **Custom data**. Over the API, send
`customData` once for each condition, up to 10. All of them must match exactly:

```bash
# Runs tagged orderId=A-7
auth="Authorization: Bearer $KILASFLOW_TOKEN"
curl -G "$KILASFLOW_HOST/api/v1/executions" -H "$auth" --data-urlencode 'customData=orderId=A-7'

# Runs for customer c42 that saved any orderId at all
curl -G "$KILASFLOW_HOST/api/v1/executions" -H "$auth" \
  --data-urlencode 'customData=customer=c42' --data-urlencode 'customData=orderId'
```

A condition no label could have, such as a key with a space, is a `422`. The SDK takes
`customData: { orderId: 'A-7', customer: true }`. A workflow cannot read its own labels.

## The event stream

`GET /api/v1/executions/{id}/events` sends what happens in a run as server-sent events, and
closes when the run ends. A client that reconnects sends `Last-Event-ID` and goes on from
there. [Events](/reference/api/events/) lists the names, and [Get the
results](/guides/get-notified/#the-event-stream-of-a-run) has a client.

Events can be missed, and one with more than 1 KB of data can come without it. It then has
`dataOmitted: true`. Read the run itself for its result. Ignore names you do not know. No
server sends `node.output` or `workflow.saved` yet, so do not wait for them.

For a run that waits, a stream opened after a restart of the server starts with
`execution.waiting`, without an event id.

### The AI call log

Every node that calls a model records its calls to models and tools. Read them in the **Logs**
panel under the canvas, on the run's page, or as `aiLog` on the node's record in
`GET /api/v1/executions/{id}`.

| Field | Meaning |
| --- | --- |
| `id`, `parentId` | A tool call names the model call that asked for it. |
| `kind`, `name`, `source` | `model` or `tool`, its name, and the node that provides a tool |
| `item`, `iteration` | The input item, and the turn of the agent |
| `purpose` | Of a model call: `step` for an agent's turn, `answer`, or `repair` when the answer did not fit the schema |
| `status`, `startedAt`, `durationMs` | `running`, `completed` or `failed`, and the times |
| `messages`, `previousMessages` | The messages this call added, and how many earlier ones went with it |
| `response`, `usage`, `finishReason` | The model's answer, its tokens, and why it stopped |
| `input`, `output`, `error` | What a tool got and gave back, or why it failed |
| `truncated` | The fields that were cut, with their size in bytes |

A text keeps its first 8 KiB. A node keeps 512 KiB of text and 1,000 calls, and
`droppedEntries` counts the rest. Credentials are `[redacted]`, and pictures are only counted.
Audio transcriptions are not logged. What an AI Agent Tool did is in the log of the agent that
called it.

## Test runs

A run started with `"test": true` tells your own API that it is a test. Requests from node packs
then carry `X-KilasFlow-Execution-Test: true`, and `$execution.test` is true in expressions.
Nothing else changes: a test run that sends a mail sends it. See [Test
runs](/guides/test-runs/).
