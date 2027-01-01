---
title: Test and debug a workflow
description: Run a workflow with sample data, read what went into and out of each node, find the run that failed, and fix what stopped it.
---

Every run keeps what each node received, put out and said when it failed. To debug, find
the first node whose output is not what you meant, and look at its input.

## Run it from the editor

**Execute** runs the workflow as it is on the canvas, unsaved changes included. It does
not have to be active.

| Trigger | What the editor asks for |
| --- | --- |
| Webhook | A request as JSON, usually with `headers`, `query` and `body`. Press **Run with this request**. |
| Form | The form's own questions. Files can only be sent from the form itself. |
| Chat | A message in the chat below the canvas. Sending one saves your changes. |

**Execute step** on a node runs it and what it needs, and nothing after it. **Execute
previous nodes**, in the right-click menu, stops just before it. Both start with the data
of your last run and use its outputs where nothing changed, so press **Execute** once
first. **Stop run** ends a run.

These are real runs: a node that sends a message sends it. The **Test run** button with
the flask only marks your runs as tests. [Test runs](/guides/test-runs/) says how your
API or an IF node acts on the mark.

## Read what a node did

Double-click a node. **Input** is on the left, its parameters in the middle, **Output**
on the right.

- **Schema** lists the fields, **Table** shows one row per item, **JSON** shows
  everything. Drag a field from Input into a parameter to use its value. A box that
  takes the names of fields, such as **Fields to sort by**, gets the name.
- Hover over a row, and the item it [came from or became](/concepts/items-and-lineage/)
  is marked on the other side.
- Under a field in **Expression** mode, **Result** shows what the expression gives for
  an item of the last run.
- A node that ran more than once, as in a loop, has a selector for each run.
- With a Chat Trigger or an AI Agent, the **Logs** panel below the canvas shows each
  call to a model or a tool.

### Pin an output

Pin a node to keep its output while you work on what comes after it, such as a slow API
or a paid model. Select it and press `P`, or right-click it and choose **Pin data**.
**Edit pinned data** lets you type the items yourself.

Only manual runs use pinned data. Save to keep the pins. Files cannot be pinned.

## Find a run

The **Executions** tab beside **Editor** lists this workflow's runs. The **Executions**
page in the menu lists every workflow's, and filters by status, workflow, start time and
custom data.

To find a run by an order number, add an **Execution Data** node and save a key such as
`orderId`. Then type `orderId=A-7` in the **Custom data** filter, or `orderId` alone for
any value. It has [limits](/concepts/execution-model/#custom-execution-data).

Open a run and select a node for its input, output, console, error and **Attachments**.
From a finished run you can:

- **Debug in editor**: opens the workflow with this run's outputs pinned, so you can
  work on the step that failed. Unpin the nodes when you are done.
- **Retry with original workflow**: the same input through the version that ran.
- **Retry with current workflow**: the same input through your latest saved version, to
  check a fix.

A retry starts at the first node, so it sends again what the first run already sent.

## Hear about failures

Choose an **Error workflow** in **Workflow settings**. Its **Error Trigger** gets the
error, the node and the run's id each time a run fails. It does not have to be active.
[Get the results](/guides/get-notified/#an-error-workflow-that-calls-your-backend)
builds one.

A node's **Settings** tab lets it [try again or go on after a
failure](/concepts/execution-model/#failure-retries-and-tolerance).

### A trigger that starts nothing

Mail, Google, RSS, RabbitMQ and Kafka triggers ask another service for work. When that
fails there is no run to look at, so the editor tells you, above the canvas, on the
trigger and in its panel, with what is wrong and when it tries again. The list of
workflows shows **Trigger failing**. Once you change a credential or publish the
workflow, it tries again at once.

The message never holds an address or a login. The error itself is in the server's log.
Your backend can read the same from
[`GET /api/v1/workflows/{id}/triggers`](/reference/api/workflows/#list-how-a-workflows-triggers-are-doing).

## What you see, and what to do

| What you see | What it means | What to do |
| --- | --- | --- |
| `URL is required`, `requires a … credential`, or `requires a connection on port "Chat Model"`, and no run | Something is missing in the workflow. | Click the message to open the node, and fill it in. |
| `credential "cred_…" no longer exists in this workspace` | The credential was deleted. | Pick another in the node, then save. |
| `cannot read toUpperCase() of undefined` | An expression calls a function on a field the item does not have. | Compare the path with **Input**. If the field may be absent, write [`?.` or `??`](/concepts/expressions/#missing-values). |
| `Cannot read properties of undefined (reading 'name') [line 1]` | The same, in a Code node. | Log the item with `console.log`, and read it under **Console** in the run. |
| A field is empty, and the run succeeded | A path that does not exist gives nothing. | Correct the path in the first node with the empty field. |
| `no node named "Nope" in this workflow` | The node was renamed or deleted. | Use its present name in `$('…')`. |
| `request target is not allowed: private address 192.168.1.10`, or `loopback address 127.0.0.1` | The server refuses requests to private networks and to itself. | Use a public address, or ask whoever runs the server to [allow that host and port](/concepts/safety-boundaries/#outbound-http). |
| The webhook answers `404`, `No active workflow is bound to this webhook.` | The workflow is not active, the method is wrong, or the address is. | Switch the workflow on, compare the **HTTP method**, and copy the **Webhook URL** again. |
| The workflow never starts, and **Executions** is empty | Nothing reached the trigger. | Check that it is **Active** and shows no notice about a trigger. For a webhook, look at the sender's own log. See [which trigger to use](/concepts/webhooks/#which-trigger-to-use). |
| Your change works with **Execute**, and callers still get the old answer | Saving does not change what an active workflow runs. | Open **History**, select the new revision and **Publish** it. |
| The nodes after one are **Not reached** | That node put out no items, or they went down the other branch. | Read its **Output**. **Always output data** in its **Settings** lets the branch go on with one empty item. |
| The run stays **Queued** | Every worker is busy, or none is running. | Stop runs that hang, or ask whoever runs the server about [`execution.max_concurrent`](/concepts/execution-model/#timeouts-and-concurrency). |
| The run stays **Waiting** | It waits for a time, a call or a person. | Its page says which. **Stop waiting run** ends it. |
| `context deadline exceeded` | The run or a node reached its time limit. A run gets two minutes by default. | Raise **Execution timeout** in **Workflow settings**, or **Timeout** in the node's **Settings**. |

From a terminal, [`kilasflow exec get`](/reference/cli/#kilasflow-exec) prints the same
record, and `kilasflow debug eval` tries an expression on a finished run. A [coding
agent](/guides/build-with-a-coding-agent/) can do this for you.
