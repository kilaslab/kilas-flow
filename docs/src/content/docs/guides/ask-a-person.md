---
title: Ask a person and wait
description: Stop a workflow until somebody approves, picks an option or types an answer, and decide what happens when nobody does.
---

A workflow can stop in the middle, ask somebody a question, and go on with the
answer. While it waits it holds no worker, and it survives a restart of the
server.

## Choose how to ask

| Use | Who is asked | What the next node reads | Take it when |
| --- | --- | --- | --- |
| **Send Email**, *Operation* **Send and wait for response** | One or more addresses. The first answer counts. | `data.approved`, `data.text`, or one field per form field: `data.Decision` | you have a mail server. |
| **Gmail**, the same operation | One address | The same | you send from a Google account. |
| **Telegram**, *Operation* **sendAndWait** | A chat or a group. Anybody in it can press the button. | `data.approved` or `data.text`; no form | the answer should come within minutes. |
| **Form Page** after a **Form** trigger | The person who sent the form | That page's fields: `Phone` | the same person has more to fill in, and the next page depends on the last. |
| **Wait**, *Resume* **On form submitted** | Whoever you send its link to, `resumeFormUrl` | The fields. With no fields it is an approval page, linked as `approvalUrl`, and gives `approved` and `note`. | the question goes out some other way, such as WhatsApp or your own app. |
| **Wait**, *Resume* **On webhook call** | A program: whatever posts to `resumeUrl` | The request: `body.answer` | your own page or backend collects the answer. |
| **Respond to Chat**, *Operation* **Send a message and wait for the reply** | The person who is chatting | `chatInput` | the workflow starts from a [chat](/concepts/chat-trigger/#respond-to-chat). |
| **Human Review** between an AI Agent and its tools | A person you choose, by page, chat, Telegram, Gmail or another workflow | Nothing. The tool runs, or the agent reads that it was refused. | [an agent](/guides/ai-agents/#ask-a-person-before-a-tool-runs) wants to do something risky. |
| A node pack's operation that waits | Whoever the service asks | What the service sends back | your product has [its own way of asking](/guides/node-authoring/#an-operation-that-waits-for-the-answer). |

A Wait node sends nothing. Put the node that sends the link before it, and the
Wait right after. The link is an expression on `$execution`, such as
`{{ $execution.resumeFormUrl }}`.

The first three nodes ask once for all their items. To ask about each item in
turn, put the node on the *loop* output of a **Loop Over Items** and lead it back
to the loop.

## Example: approve large orders

An order of up to 1000 is processed at once. A larger one waits for the manager.
You need an [SMTP credential](/concepts/credentials/) and the server's public
address in `server.public_url`.

1. **Webhook**: *HTTP method* `POST`, *Respond* **Immediately**. The order
   looks like `{"id": "A-7", "customer": "Ada", "total": 1800}`.
2. **IF**, named `Over the limit`: `{{ $json.body.total }}`, as a number, greater
   than `1000`. Connect its *false* output to `Process order` in step 5.
3. **Send Email** on the *true* output, named `Ask the manager`:

   | Field | Value |
   | --- | --- |
   | Operation | Send and wait for response |
   | From email, To email | Your shop's address, the manager's address |
   | Subject | `Order {{ $json.body.id }} needs a yes` |
   | Message | `{{ $json.body.customer }} ordered for {{ $json.body.total }}. Go ahead?` |
   | Response type | Custom form |
   | Form fields, first | *Label* `Decision`, *Field type* Radio buttons, *Required field* on, *Options* `Approve` and `Reject` |
   | Form fields, second | *Label* `Reason`, *Field type* Textarea |
   | Options, Limit wait time | 2 days |

4. **Switch**, named `Answer`, with *Fallback output* **Extra output** and these
   *Routing rules*:

   ```json
   [
     {"outputKey": "Approve", "conditions": {"combinator": "and", "conditions": [
       {"leftValue": {"mode": "expression", "value": "{{ $json.data?.Decision }}"},
        "operator": {"type": "string", "operation": "equals"}, "rightValue": "Approve"}]}},
     {"outputKey": "Reject", "conditions": {"combinator": "and", "conditions": [
       {"leftValue": {"mode": "expression", "value": "{{ $json.data?.Decision }}"},
        "operator": {"type": "string", "operation": "equals"}, "rightValue": "Reject"}]}}
   ]
   ```

5. Three nodes for the three ends: `Process order` on *Approve*, one that turns
   the order down on *Reject*, and one that reminds somebody on *Fallback*, where
   the run arrives when nobody answered in time.

After the question the item is the answer, not the order. Read the order from
the trigger: `{{ $('Webhook').item.json.body.id }}`. The reason is
`{{ $json.data.Reason }}`.

Send an order of 1800. The manager gets a mail with a **Respond** button, and the
run waits. Without a mailbox at hand, open the run and press **Review**: it is
the same page.

**One press instead of a form.** *Response type* **Approval** puts an Approve
button in the message and gives `data.approved`. For a second button that says
no, the node's parameters need
`"approvalOptions": {"values": {"approvalType": "double"}}`. The editor has no
field for it, so write it in the [workflow's
JSON](/start/first-workflow/#5-the-same-workflow-over-the-api).

## When nobody answers

| Node | With no limit set | When your limit passes |
| --- | --- | --- |
| Send Email, Gmail, Telegram | The run fails after 7 days | The run goes on with the items the node was given |
| Wait, Respond to Chat | The run fails after 24 hours | The same |
| Form Page | The run fails after 24 hours | It has no limit of its own |
| Human Review | 24 hours | The tool does not run, and the agent is told so |
| A pack's operation | One day, unless the pack says otherwise | The run fails |

Seven days is the longest any of them waits. A run that fails this way has the
error `wait.expired`. Waiting does not use up the run's own time limit.

After a limit there is no answer in the item, so the example reads
`$json.data?.Decision` with a question mark and has a fallback.

## What to know before you rely on it

- **The link is the permission.** Whoever has it can answer, without signing in.
  So can anybody who may open the run.
- **It works once.** A second answer gets `409` and changes nothing. After the
  time limit the page answers `410`.
- **Opening the link decides nothing.** Only the button on the page does, so a
  mail scanner that follows links cannot approve an order.
- **The links need the server's address.** Without
  [`server.public_url`](/operate/configuration-reference/#serverpublic_url) the
  mail and Telegram nodes fail before they send anything. A Wait node does wait,
  but `$execution.resumeUrl` has no host in it.
- **Switching the workflow off does not end the wait.** The run goes on when the
  answer comes, with the version of the workflow it started with.

Some runs cannot stop:

- **A workflow that another one calls and waits for** fails at the question. Ask
  in the calling workflow, or [start the other one in the
  background](/concepts/execution-model/#sub-workflows).
- **An API endpoint set to [Fast](/concepts/api-endpoints/#durable-or-fast)** with
  such a node in it cannot be activated.
- **An AI agent's tool** cannot be a Send and Wait. Use Human Review.
- **A caller does not wait for days.** A webhook that answers *When the last node
  finishes* gives its caller a `504` after 30 seconds, while the run waits on.
  Answer immediately, or with a Respond to Webhook node before the question.

## See what is waiting

Under **Executions**, set the status filter to **Waiting**. Open a run to read
the question, answer it with **Review** (**Open approval page** for a Wait node
with no fields), or end it with **Stop waiting run**.

Over the API, `GET /api/v1/executions?status=waiting` lists the runs, and
`GET /api/v1/executions/{id}` gives `waitingQuestion`, `resumeUrl` (not to a
[scoped key](/operate/tenants/)) and, when the wait has a limit, `resumeAt`. [How a run
works](/concepts/execution-model/#suspending-to-storage-and-resuming) explains
how the wait is stored.
