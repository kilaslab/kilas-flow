---
title: Test and debug a workflow
description: Run a workflow with sample data, read what went into and out of each node, find the run that failed, and fix what stopped it.
---

Every run keeps what each node received, what it put out and what it said when it
failed. Debugging is reading that record: find the first node whose output is not
what you meant, and look at its input.

## Run it from the editor

**Execute** runs the workflow as it is on the canvas, unsaved changes included. It
does not have to be active.

- **A Webhook trigger** has no request to start from, so the editor asks for one
  as JSON. Most workflows read `headers`, `query` and `body`. Press **Run with
  this request**; the browser remembers it for the next run.
- **A Form trigger** shows its own questions, to fill in as a visitor would. Files
  can only be sent from the form itself.
- **A Chat Trigger** opens the chat below the canvas. Sending a message saves your
  changes and runs the workflow.
- **Execute step** on a node runs it and what it needs, and nothing after it.
  **Execute previous nodes**, in the node's right-click menu, stops just before
  it. Both take the outputs of your last run where nothing changed above the node,
  so press **Execute** once first. After you reload the editor, do that again.
- **Stop run** takes the place of the **Execute workflow** button while a run goes.

These are real runs: a node that sends a message sends it. The **Test run** button
with the flask marks the runs you start as tests, which stops nothing by itself.
[Test runs](/guides/test-runs/) says how your API or an IF node acts on the mark.

## Read what a node did

Double-click a node. **Input** is on the left, its parameters in the middle,
**Output** on the right.

- **Schema** lists the fields, **Table** shows one row per item, **JSON** shows
  everything. Drag a field from Input into a parameter to use its value.
- Hover over a row of a table, and the item it came from, or became, is marked on
  the other side. **Show item lineage** in the JSON view prints the link itself.
  [Items between steps](/concepts/items-and-lineage/) explains it.
- A node that ran more than once, as in a loop, has a selector for each run.
- Under a field in **Expression** mode, **Result** shows what the expression gives
  for an item of the last run, while you type. Step through the items with the
  arrows beside it.

With a Chat Trigger or an AI Agent on the canvas, the **Logs** panel below it
shows each call to a model or a tool, with what went in and what came out. In a
chat workflow it also lists the steps of the run, and **Show in logs** on a
message opens the run behind that message.

### Pin an output

Pin a node to stop it from running while you work on what comes after it: a slow
API, a paid model, a trigger. Select it and press `P`, or right-click it and
choose **Pin data**. **Edit pinned data** lets you type the items yourself.

Only manual runs use pinned data. A webhook or a schedule runs the node. Pins are
part of the workflow, so save to keep them. Files cannot be pinned.

## Find a run

The **Executions** tab beside **Editor** lists this workflow's runs. The
**Executions** page in the menu lists every workflow's, and filters by status,
workflow, start time and custom data.

To find a run by an order number or a customer, add an **Execution Data** node and
save a key such as `orderId`. Then type `orderId=A-7` in the **Custom data** filter,
or `orderId` alone for any value. [Custom execution
data](/concepts/execution-model/#custom-execution-data) has the limits.

Open a run to see the graph as it ran. Select a node for its input, output,
console and error. Files are under **Attachments**, to view or download.

From a finished run you can:

- **Debug in editor**: opens the workflow with this run's outputs pinned, so you
  can work on the step that failed without calling anything before it. Unpin the
  nodes, or undo, when you are done.
- **Retry with original workflow**: the same input through the version that ran.
- **Retry with current workflow**: the same input through your latest saved
  version, to check a fix.

A retry starts at the first node, so what the first run already sent is sent
again.

## Hear about failures

Choose an **Error workflow** in **Workflow settings**. It starts from its **Error
Trigger** each time a run of this workflow fails, with the error, the node and the
run's id. It does not have to be active. [Get the
results](/guides/get-notified/#an-error-workflow-that-calls-your-backend) builds
one.

To let a node try again, or go on after a failure, use its **Settings** tab:
[Failure, retries and
tolerance](/concepts/execution-model/#failure-retries-and-tolerance).

## What you see, and what to do

| What you see | What it means | What to do |
| --- | --- | --- |
| `URL is required`, `requires a … credential`, or `requires a connection on port "Chat Model"`, and no run | The workflow was checked before it started, and something is missing. | Click the message to open the node, and fill in the field, credential or connection. |
| `credential "cred_…" no longer exists in this workspace` | The credential this node uses was deleted. | Pick another in the node, then save. |
| `cannot read toUpperCase() of undefined` | An expression calls a method on a field the item does not have. | Compare the path with **Input**. If the field may be absent, write `?.` or `??`: [missing values](/concepts/expressions/#reading-what-is-not-there-gives-nothing-calling-something-on-it-fails). |
| `Cannot read properties of undefined (reading 'name') [line 1]` | The same, in a Code node, with the line. | Log the item with `console.log`, and read it under **Console** in the run. |
| A field is empty, and the run succeeded | A path that does not exist gives nothing rather than an error. | Look for the first node with the empty field, and correct the path there. |
| `no node named "Nope" in this workflow` | An expression names a node that was renamed or deleted. | Use the node's present name in `$('…')`. |
| `request target is not allowed: private address 192.168.1.10`, or `loopback address 127.0.0.1` | The server refuses requests to private networks and to itself. | Use a public address, or ask whoever runs the server to allow that one host and port: [Outbound HTTP](/concepts/safety-boundaries/#outbound-http). |
| The webhook answers `404`, `No active workflow is bound to this webhook.` | The workflow is not active, the method is not the node's, or the address is wrong. The answer is the same for all three. | Switch the workflow on, compare the **HTTP method**, and copy the **Webhook URL** from the node again. |
| The workflow never starts, and **Executions** is empty | Nothing reached the trigger. | Check that it is **Active** and that no notice about a trigger is open. For a webhook, look at the sender's own log. [Which trigger to use](/concepts/webhooks/#which-trigger-to-use) says what starts each one. |
| Your change works with **Execute**, and callers still get the old answer | Saving does not change what an active workflow runs. | Open **History**, select the new revision and **Publish** it. |
| The nodes after one are **Not reached** | That node put out no items, or they went down the other branch. | Read its **Output**. **Always Output Data** in its **Settings** lets the branch go on with one empty item. |
| The run stays **Queued** | Every worker is busy, or no worker is running. | Stop runs that hang. If none do, ask whoever runs the server about [`execution.max_concurrent`](/concepts/execution-model/#timeouts-and-concurrency) and its workers. |
| The run stays **Waiting** | It waits for a time, a call or a person. It is not stuck. | Its page says which, with a button for the person's answer. **Stop waiting run** ends it. |
| `context deadline exceeded` | The run, or one node, reached its time limit. A run gets two minutes unless the server or the workflow says otherwise. | Look at which node took the time. Then raise **Execution timeout** in **Workflow settings**, or **Timeout** in the node's **Settings**. |

From a terminal, `kilasflow exec get` prints the same record, and `kilasflow debug
eval` tries an expression on a finished run without running it again: see the
[command line](/reference/cli/#kilasflow-exec). A [coding
agent](/guides/build-with-a-coding-agent/) can do the same for you.
