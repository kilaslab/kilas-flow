---
title: Ask a person and wait
description: Stop a workflow until somebody approves, picks an option or types an answer, and decide what happens when nobody does.
---

A workflow can stop, ask somebody a question, and go on with the answer. While it waits
it holds no worker, and a restart of the server does not end the wait.

## Choose how to ask

| Use | Who is asked | What the next node reads |
| --- | --- | --- |
| **Send Email**, *Operation* **Send and wait for response** | One or more addresses. The first answer counts. | `data.approved`, `data.text`, or one field per form field: `data.Decision` |
| **Gmail**, the same operation | One address | The same |
| **Telegram**, *Operation* **sendAndWait** | A chat or a group. Anybody in it can press the button. | `data.approved` or `data.text`; no form |
| **Form Page** after a **Form** trigger | The person who sent the form | That page's fields: `Phone` |
| **Wait**, *Resume* **On form submitted** | Whoever you send its link to, `resumeFormUrl` | The fields. With no fields it is an approval page, linked as `approvalUrl`, and gives `approved` and `note`. |
| **Wait**, *Resume* **On webhook call** | A program that calls `resumeUrl`, with a `POST` unless you set *HTTP method* | The request: `body.answer` |
| **Respond to Chat**, *Operation* **Send a message and wait for the reply** | The person who is [chatting](/concepts/chat-trigger/#respond-to-chat) | `chatInput` |
| **Human Review** between an AI Agent and its tools | A person you choose | Nothing. The [tool runs](/guides/ai-agents/#ask-a-person-before-a-tool-runs), or the agent reads that it was refused. |
| A node pack's [operation that waits](/guides/node-authoring/#an-operation-that-waits-for-the-answer) | Whoever the service asks | What the service sends back |

A Wait node sends nothing. Send its link with the node before it, as an expression such
as `{{ $execution.resumeFormUrl }}`. This is how you ask over WhatsApp or in your own
app.

Send Email, Gmail and Telegram ask once for all their items. To ask about each item, put
the node on the *loop* output of a **Loop Over Items** and lead it back to the loop.

## Example: approve large orders

An order of up to 1000 is processed at once. A larger one waits for the manager. You
need an [SMTP credential](/concepts/credentials/) and the server's public address in
`server.public_url`.

1. **Webhook**: *HTTP method* `POST`, *Respond* **Immediately**. The order looks like
   `{"id": "A-7", "customer": "Ada", "total": 1800}`.
2. **IF**: `{{ $json.body.total }}`, as a number, greater than `1000`. Connect its
   *false* output to `Process order` in step 5.
3. **Send Email** on the *true* output:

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

4. **Switch**, with *Fallback output* **Extra output** and these *Routing rules*:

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

5. Three nodes for the three ends: `Process order` on *Approve*, one that turns the
   order down on *Reject*, and one that reminds somebody on *Fallback*, where the run
   arrives when nobody answered in time.

After the question, the item is the answer. Read the order from the trigger, as
`{{ $('Webhook').item.json.body.id }}`, and the reason as `{{ $json.data.Reason }}`.

Send an order of 1800. The manager gets a mail with a **Respond** button. Without a
mailbox at hand, open the run and press **Review**: it is the same page.

![The settings of the Send Email node: 1, Operation. 2, Response type](../../../assets/guides/ask-settings-light.webp)

![The page the manager sees: the question, Approve and Reject, and a field for the reason](../../../assets/guides/ask-page-light.webp)

### One press instead of a form

*Response type* **Approval** puts an Approve button in the message and gives
`data.approved`. A second button that says no needs
`"approvalOptions": {"values": {"approvalType": "double"}}` in the node's parameters.
The editor has no field for it, so write it in the [workflow's
JSON](/start/first-workflow/#5-the-same-workflow-over-the-api).

## When nobody answers

| Node | With no limit set | When your limit passes |
| --- | --- | --- |
| Send Email, Gmail, Telegram | The run fails after 7 days | The run goes on with the items the node was given |
| Wait, Respond to Chat | The run fails after 24 hours | The same |
| Form Page | The run fails after 24 hours | It has no limit of its own |
| Human Review | 24 hours | The tool does not run, and the agent is told so |
| A pack's operation | One day, unless the pack says otherwise | The run fails |

No wait can be longer than seven days. A run that fails this way has the error
`wait.expired`. Waiting does not count towards the run's time limit.

## Who can answer

- **Whoever has the link can answer**, without signing in. So can anybody who may open
  the run.
- **It works once.** A second answer gets `409`, and one after the time limit gets
  `410`.
- **Opening the link decides nothing.** Only the button does, so a mail scanner cannot
  approve an order. The exception is a Wait **On webhook call** with *HTTP method* **GET**:
  whatever opens its link, a preview or a scanner too, ends the wait. Opening the approval
  page still ends nothing.

## Where it does not work

- **Without [`server.public_url`](/operate/configuration-reference/#serverpublic_url)**
  the mail and Telegram nodes fail before they send anything, and `$execution.resumeUrl`
  has no host in it.
- **In a workflow that another one calls and waits for**, the question fails. Ask in the
  calling workflow, or [start the other one in the
  background](/concepts/execution-model/#sub-workflows).
- **In an API endpoint set to [Fast](/concepts/api-endpoints/#durable-or-fast)**: it
  cannot be activated.
- **As a tool of an AI agent.** Use Human Review.
- **While a caller waits.** A webhook that answers *When the last node finishes* gives
  `504` after 30 seconds, and the run waits on. Answer immediately, or with a Respond to
  Webhook node before the question.

Switching the workflow off does not end a wait.

## See what is waiting

Under **Executions**, set the status filter to **Waiting**. Open a run to read the
question. Answer it with **Review**. For a Wait node that is **Open form**, or **Open approval
page** when its form has no fields. End the run with **Stop waiting run**.

Over the API, `GET /api/v1/executions?status=waiting` lists the runs.
`GET /api/v1/executions/{id}` gives `waitingQuestion`, `resumeAt` when the wait has a
limit, and `resumeUrl` with its `resumeMethod`, which a [scoped key](/operate/tenants/) does not get.
