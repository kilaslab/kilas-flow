---
title: Triggers and webhooks
description: Choose what starts a workflow, give it a webhook address, protect that address and decide what the caller gets back.
sidebar:
  order: 8
---

A workflow starts from a **trigger**. The Webhook trigger gives it an address, and
every HTTP request to that address starts a run:

1. Put a **Webhook** node at the start of a workflow and set its *HTTP method* to
   `POST`.
2. Save and activate the workflow.
3. Copy the **Webhook URL** from the top of the node's properties, and call it:

```sh
curl -X POST "https://flows.example.com/webhook/<route>" \
  -H 'Content-Type: application/json' -d '{"email":"ada@example.com"}'
# {"message":"Workflow was started"}
```

![The top of a Webhook node’s settings, with Copy URL beside the address marked](../../../assets/guides/webhook-url-light.webp)

The next node reads the email as `{{ $json.body.email }}`.

:::caution[The address is public]
A Webhook node with *Authentication* set to None runs for anyone who has its
address. [Choose a sign-in](#authentication-on-the-way-in) whenever the sender can
use one.
:::

## Which trigger to use

A workflow may hold several triggers. Each one starts a run of its own. All of them
except the Manual Trigger and the Error Trigger need the workflow to be active.

| Trigger | A run starts when |
| --- | --- |
| **Manual Trigger** | you press Execute, or your backend [runs the workflow by id](/guides/trigger-workflows/#run-a-workflow-by-id) |
| **Webhook** | an HTTP request reaches its address |
| **API Endpoint** | a request matches a method and path you chose, such as `GET /v1/users/:id`: see [API endpoints](/concepts/api-endpoints/) |
| **Form** | somebody submits the [form](#form) it serves |
| **When chat message received** | somebody writes in the chat: see [Chat Trigger](/concepts/chat-trigger/) |
| **Tool Trigger** | your product's own AI agent [calls it by name](/guides/agent-tools/) |
| **MCP Server Trigger** | an MCP client lists or calls the [tools attached to it](#mcp-server-trigger) |
| **Host Event** | your backend [publishes an event](#host-events) it listens for |
| **Schedule** | a [time comes due](#scheduling) |
| **Slack**, **WhatsApp**, **Telegram** and **WAHA** triggers | the service [delivers an event](#triggers-a-service-calls) |
| **Email (IMAP)**, **Gmail**, **Google Calendar**, **Google Drive**, **Google Sheets** and **RSS Feed** triggers | the server [looks and finds something new](#triggers-that-look-for-something-new) |
| **RabbitMQ** and **Kafka** triggers | a message arrives in a [queue or topic](/guides/message-queues/) |
| **Error Trigger** | a workflow that names this one as its error workflow [fails](/guides/get-notified/#an-error-workflow-that-calls-your-backend) |
| **When Executed by Another Workflow** | an [Execute Sub-workflow](/concepts/execution-model/#sub-workflows) node calls it |

## The address

The address is `/webhook/` and a random route of 32 characters. Each trigger node has
its own. It exists before you activate the workflow, so you can give it to the sender
first. It stays the same when you switch the workflow off and on.
`GET /api/v1/workflows/{id}/webhooks` lists the addresses, without a host.

The node's *Path* is a label for you, and is not in the address. It has one other
use, [path parameters](#shapes-what-the-trigger-emits).

There is no separate test address. To try a workflow without a sender, press
**Execute** and type a sample request as JSON. The workflow does not have to be
active.

### Try it with a real request

Before the workflow is active, its trigger can take one request from the real sender,
so you build with the data it really sends:

1. Press **Execute**, then **Wait for a real request**.
2. Send the request within 5 minutes, for example with the test button of the other
   service. The sender gets a `200`, and nothing runs.
3. The request is now your sample. Press **Run with this request** to try the workflow with it.

![The sample dialog while it waits, with the address to send the request to and the time left](../../../assets/guides/webhook-listen-light.webp)

**Execute step** on the Webhook asks for the request too, so you can catch one before the
steps after it exist.

The request is checked as on an active workflow: the method, the sign-in, the IP
allow-list and the filter. It is kept for 15 minutes, without its files, and secrets in
it read `[redacted]`. Once the workflow is active, every request runs it, so there is
nothing to wait for. Forms, chats, MCP servers and API endpoints do not have this.

The same from a terminal is [`kilasflow workflow
listen`](/reference/cli/#get-a-real-request-while-you-build), in the API `POST
/api/v1/workflows/{id}/webhooks/{nodeId}/listen`, and for an agent over MCP
`workflow_listen`.

## Shapes: what the trigger emits

The Webhook node puts out one item:

| Field | What it holds |
| --- | --- |
| `body` | The decoded body, by its `Content-Type`: a JSON value, form fields, an XML document as an object, or text. A form field sent twice is a list. |
| `headers` | The request headers, with lower-case names. |
| `query` | The query string. |
| `params` | The path parameters. With *Path* `orders/:id`, a call to `/webhook/<route>/42` gives `{"id": "42"}`. |
| `webhookUrl`, `executionMode` | The address that was called, and `production`. |
| `jwtPayload` | The claims of the token, with JWT auth only. |

### Files in a request

Turn on **Receive files** (`receiveFiles`) under the node's *Options* to get a file as a file. It is
then in the binary field named after its form field, or in `data` if the whole body is the file. `body`
holds its name, type and size. [API endpoints](/concepts/api-endpoints/#files) work the same way, and
that section has the limits. With **File property prefix** (`binaryPropertyName`) `doc`, the files are
called `doc0`, `doc1` and so on.

With the option off, the default, a file is `{fileName, mimeType, fileSize, data}` inside `body`, with
`data` in base64. If you turn it on later, change the nodes that read `data`.

A trigger from a node pack has [the shape its pack chose](/reference/node-packs/).

:::caution[Stored as it arrived]
The database keeps the headers and body as the caller sent them, and so do your
backups. The API and the editor show credentials as `[redacted]`. The header that
Header auth checks is the exception: its value is never stored. See
[Security](/operate/security/).
:::

## Four ways to answer

*Respond* (`responseMode`) decides what the caller gets back. There are three choices,
and a filter can answer before any of them.

| Respond | The caller gets |
| --- | --- |
| **Immediately** (`immediate`, the default) | `200 {"message":"Workflow was started"}`, before the run has done anything |
| **When the last node finishes** (`lastNode`) | the output of the last node that produced items |
| **Using a Respond to Webhook node** (`responseNode`) | what that node says, at the moment it runs |
| A [trigger filter](#trigger-filters) that refuses the request | `200 {"filtered": true, "reason": "…"}`, and no run |

**Immediately** suits work that takes longer than the sender will wait. Under
*Options*, *Response code* sets the status (200 to 599). *Response data* sends your own text as `text/html`, and *No response body*
sends only the status.

The other two run the workflow at once. If it only computes or reads, its run is [saved just after the
answer](/concepts/execution-model/#when-a-run-is-saved).

**When the last node finishes** shapes its answer by *Response data*: the first item
as an object, all entries as an array, or the status with an empty body. If no node
after the trigger put out an item, the first choice answers
`500 {"message":"No item to return was found"}`. A field with a name such as `token`
or `password` arrives as `[redacted]`, so hand out a token with a Respond to Webhook
node.

The trigger's own settings are read before a run exists, so none of them can be an
expression. To work out a status or a header from the request, use a Respond to Webhook
node. If its *Status code* is an expression that finds nothing, the node fails, and the caller
gets a `500`.

**Using a Respond to Webhook node** sends that node's status, headers and body as
written. The rest of the workflow goes on after it, which suits Slack and WhatsApp:
they wait about three seconds. If you set no `Content-Type`, a JSON body is sent as
`application/json` and any other as `text/html`.

- **A run that ends without reaching the node** answers `200` with an empty body. The
  usual cause is a branch that put out no items, such as a data table lookup that
  found nothing. Turn on *Always output data* on that lookup and the Respond node answers
  `{}`. An *Execute query* without a row, on PostgreSQL or MySQL, puts out
  `{"rowsAffected": 0}`.
- **A binary file** is sent as a download under its own name, unless you set
  `Content-Disposition`. The server needs
  [`binary.root`](/operate/configuration-reference/#binaryroot). If API and workers
  are separate processes, both must share that storage. The caller gets `503` without
  storage and `500` for a file that cannot be read, and the server log says why.

*Response headers* under *Options* go with the workflow's answer in every mode. A Respond
to Webhook node that sets the same header wins. A refused request or a failed run is answered
without them. To send a header more than once, [name it on several rows](#one-header-several-times).

In both waiting modes a failed run answers `500 {"message":"Error in workflow"}`. The
run has the error itself.

### One header several times

Add a row for each value, with the same name. A login that sets two cookies has two rows
named `Set-Cookie`. This works under *Headers* of a Respond to Webhook node and under
*Response headers* of a trigger. In the workflow's JSON it is a list:

```json
"responseHeaders": {
  "Set-Cookie": ["session=…; Path=/; HttpOnly", "refresh=…; Path=/v1/refresh; HttpOnly"]
}
```

A header that can hold only one value is sent once, with the value of the last row. Among
these are `Content-Type`, `Location`, `ETag` and `Access-Control-Allow-Origin`.

Headers that reach past the one answer are left out: `Strict-Transport-Security`, `Alt-Svc`,
`NEL`, `Report-To`, `Upgrade` and `Transfer-Encoding`. Set the ones you need on the proxy in
front of the server. A status below 200 goes out as `200`.

Cookie names that begin with `kilasflow_` are the server's, also after `__Host-` or
`__Secure-`. An answer goes out without such a cookie. The `"cookies"` and `"*"` parts of a
`Clear-Site-Data` header are left out too, because they would clear the server's cookies. To
remove a cookie of your own, send it empty with `Max-Age=0`. A workflow doesn't see the
server's cookies in `$json.headers.cookie` either, only the others.

### Trigger filters

**Only run when** (`triggerFilter`) starts a run only for the events you want. The
Webhook, Host Event and node pack triggers have it. It takes the conditions of the IF
node and reads the trigger's item. An event that does not match starts no run and
leaves nothing under Executions.

```json
"triggerFilter": {
  "combinator": "and",
  "options": { "caseSensitive": true, "typeValidation": "loose" },
  "conditions": [
    {
      "leftValue": { "mode": "expression", "value": "{{ $json.body.channel }}" },
      "rightValue": "whatsapp",
      "operator": { "type": "string", "operation": "equals" }
    }
  ]
}
```

`$now` and `$today` read the workflow's time zone, or the server's when it has none, as in
the workflow itself.

With `typeValidation` `loose`, a `dateTime` condition also reads a timestamp: `1767225600` in
seconds or `1767225600000` in milliseconds, as a number or as text. An empty text is no number:
it is empty, and not equal to 0.

A filter that cannot be evaluated refuses the event too, and `reason` says why. Activate or
publish the workflow again after you change a filter.

## Authentication on the way in

Each mode checks the caller against a [credential](/concepts/credentials/) you attach
to the trigger. A refused request never becomes a run.

| Authentication | What the caller sends |
| --- | --- |
| None (`none`) | Nothing. Anyone with the address may call. |
| Basic auth (`basicAuth`) | A user name and password. |
| Header auth (`headerAuth`) | The header your credential names, with its secret value. |
| JWT auth (`jwtAuth`) | `Authorization: Bearer <token>`, signed with your credential's key. |
| Bearer auth (`bearerAuth`), MCP Server Trigger only | `Authorization: Bearer <token>`, with the credential's fixed token. |

- **JWT auth** takes HS algorithms with a shared passphrase, and RS, PS and ES with a
  PEM public key. The token must use the algorithm the credential names. `exp` and
  `nbf` are checked when the token has them. **A token without `exp` never expires.**
- **A wrong, missing or expired secret** is a `401`.
- **A credential that is missing or cannot be used** is a `500`. The address stays
  closed.
- For an HMAC signature or a key for each client, use an [API
  endpoint](/concepts/api-endpoints/#authentication-origins-and-addresses). Your own
  product's trigger can also [check a signature](/guides/app-events/).

### Requiring authentication on every trigger

Set `webhook.require_auth` (`KILASFLOW_WEBHOOK_REQUIRE_AUTH=true`) to refuse every
trigger without a sign-in, on the whole server. It is off by default, and the log says
at start which way it is.

A call to a trigger without authentication then gets a `403` that names the workflow
and the fix. An API endpoint's refusal does not name the workflow. Such a workflow
can still be activated, and a [form](#form) without a sign-in is no longer shown.

Triggers that check their own sender pass: Telegram, Slack, WhatsApp, and a node
pack's trigger while it holds a signing secret. An IP allow-list does not count.

### Limiting who may call

The first two settings are on the node, the others under its *Options*. *Authentication*,
*Allowed origins* and *IP allow-list* take no expression, because they are read before a run
exists.

| Setting | What it does |
| --- | --- |
| **Allow multiple HTTP methods** (`multipleMethods`, `httpMethods`) | One address answers every method you pick. |
| **Delivery ID header** (`deliveryIdHeader`) | The header with the sender's own id for a delivery. The same id again within five minutes runs nothing and answers `{"duplicate": true, …}`. |
| **Allowed origins (CORS)** (`allowedOrigins`) | The sites whose pages may read the answer, separated by commas, spaces or line breaks. The default is `*`. Only browsers enforce it, so it does not stop a run. Pages on other origins cannot send cookies. |
| **IP allow-list** (`ipWhitelist`) | Addresses and CIDR ranges that may call. Others get `403`. It reads the connection's address and ignores `X-Forwarded-For`, so behind a proxy keep the list there. |
| **Ignore bots** (`ignoreBots`) | Crawlers, link previews and `curl`, by their `User-Agent`, get `200 {"filtered": true, …}` and start nothing. |

## Limits and refusals

| Limit | Default | Setting |
| --- | --- | --- |
| Request body | 1 MiB | `webhook.max_body_bytes` |
| Address and headers together | 64 KiB | fixed |
| Request with files, with *Receive files* on, or to a form with a File field | 32 MiB | [`webhook.max_upload_bytes`](/operate/configuration-reference/#webhookmax_upload_bytes) |
| Wait for an answer | 30 seconds | `webhook.response_timeout` |
| Deliveries per tenant | 600 a minute | `ratelimit.webhook_per_minute` |
| Runs waiting for a worker, per tenant | 10,000 | `execution.max_queued_per_tenant` |
| Memory for delivery ids | 5 minutes | fixed |

| Status | What happened | What the sender does |
| --- | --- | --- |
| `404` | The route is unknown, the workflow is not active, or the method is wrong. The answer is the same for all three. | Check the address, the method and that the workflow is active. |
| `408` | A large body arrived too slowly. Nothing ran. | Send it again. |
| `413` | The body is too large, or holds too many values for the server's memory. | Send less, or raise the limit. |
| `431` | The address and the headers are too large. | Send the data in the body. |
| `429` with `Retry-After` | The tenant is over its rate limit, or its queue is full. Nothing was stored. | Send it again later. |
| `429` with `code` `monthly_execution_limit_reached` | The tenant has used its [runs for the month](/operate/tenants/#runs-per-month). Nothing was stored. | Stop until the month ends or the limit is raised. |
| `503` with `Retry-After` | The server was stopping, could not reach its database, had no disk space left for it, or had too many [large requests](/operate/limits/#runs-with-much-data) to read. Nothing ran. | Send it again. |
| `503` with `Retry-After`, too busy | The server was too busy to queue the run within 5 seconds. Very likely nothing ran. | Send it again, with a delivery id if a second run would do harm. |
| `503` without `Retry-After` | The server stopped while the caller waited for the answer. | Check the run first. A second delivery can run the work twice, unless it carries a delivery id. |
| `504` | The run took longer than the wait. It goes on. | Answer immediately, or earlier with a Respond to Webhook node. |
| `507` | The run ended, and the server had no memory left for its large answer. The text says so when the run succeeded, with its execution id. | Do not send it again after a success. With an idempotency key, the same request gets the answer later. |

A server that stops gives waiting callers until the end of
[`server.shutdown_timeout`](/operate/configuration-reference/#servershutdown_timeout).

## Responses render sandboxed

A page that a workflow returns shares its address with your dashboard. So that its
script cannot act as a signed-in user, every answer under `/webhook/` has these
headers, and a workflow cannot replace them:

```
Content-Security-Policy: sandbox allow-downloads allow-forms allow-modals allow-popups allow-popups-to-escape-sandbox allow-scripts
X-Content-Type-Options: nosniff
```

In such a page scripts, forms, links and popups work. These do not:

- It cannot read cookies, and `localStorage` and `sessionStorage` throw an error.
- Its requests count as coming from the origin `null`. To call another webhook of
  yours, that one's *Allowed Origins* has to let `null` in, as `*` does.
- A browser does not show a PDF in it.

An API client sees no difference. A [form](#form) page has a stricter policy, and runs
no script at all.

## Form

The **Form** trigger (`kilasflow.formTrigger`) serves a page at its webhook address,
and starts the workflow when somebody submits it. Add a row under *Form fields* for
each field: text, email, number, date, dropdown, checkboxes, radio buttons, textarea,
password, file, a hidden field, or Custom HTML, which is shown as text.

![The settings of a Form trigger with three form fields](../../../assets/guides/node-form-light.webp)

![The page that form makes, with a name, an email address and a request](../../../assets/guides/form-page-light.webp)

The item has each value under its field's label:

```json
{
  "Name": "Ada",
  "Age": "33",
  "Tags": ["a", "b"],
  "CV": { "fileName": "cv.pdf", "mimeType": "application/pdf", "fileSize": 48213, "binaryKey": "CV" },
  "submittedAt": "2026-12-23T04:49:07Z",
  "formMode": "production"
}
```

- **Every value is text**, a number field's too, and one choice of several is text, where
  two are a list. Turn on **Read answers by field type** to get a number from a number field
  and always a list from checkboxes and a multiple-choice dropdown. A form from n8n has it on.
- **A file** is in the item's [binary field](/guides/files/) named by `binaryKey`: the
  label, with `_` for anything but a letter from a to z, a digit or `_`. With **Several
  files** on, the value is always a list, and two or more files are `CV_0`, `CV_1`.
- **Accepted file types** only sets what the browser offers first. Check the type in the
  workflow where it matters.
- **Limits:** 16 MiB for one file, 32 MiB for the page. The form shows the first one.
- *Authentication* is None, Basic auth or Header auth, for the page and for the
  submission.

What the visitor meets:

- **A required field left out** brings the form back (`400`) with the answers kept.
  Passwords and files have to be entered again.
- **Pressing the button twice**, or reloading the page after it, starts one run. The
  server remembers a sent page for 24 hours. A program that posts to the form starts a
  run each time.
- **A form that is switched off** says so (`404`).
- **The language** of the server's own words follows the browser, English or
  Indonesian. Your labels stay as you wrote them.

With *Respond* set to **When the last node finishes**, a browser reads that the form
was submitted, or that it failed. A program reads the last node's data.

## Multi-page forms

Put **Form Page** nodes (`kilasflow.form`) after a Form trigger for more pages. The run
[waits](/concepts/execution-model/#suspending-to-storage-and-resuming) at each page
until it is submitted. The page's output holds that page's fields only, so read an
earlier page by its node: `{{ $('Form').item.json.Name }}`.

- **The address** of a page is `$execution.resumeFormUrl` (`/form-waiting/{token}`).
  It works once, and a second submission changes nothing. A visitor who submits a page
  is sent on to the next one.
- **A slow step or a short Wait between pages** keeps the visitor on a page that asks
  again until the next one is ready. After a Wait of more than two minutes, or ten minutes
  in all, they see the thank-you text instead.
- **The ending** (*Page type* **Form ending**) lets the run go on once it is shown, and a
  reload shows it again for five minutes. If the visitor has left, the run goes on after
  five minutes. A redirect takes only a full `http` or `https` address.
- **A hidden field** on a later page keeps the value the run gave it, whatever the
  browser sends.

A Wait node with *Resume* **On form submitted** uses the same pages. A Form trigger in
the same workflow sends its visitor on to that form, unless the run paused before it. If
somebody else should fill it in, use a workflow without a Form trigger.

An embed session cannot open these pages.

### Send and wait

The **Send and wait for response** operation of Gmail, Send Email and Telegram asks a
person a question and pauses the run until they answer. [Ask a person and
wait](/guides/ask-a-person/) builds one, and says how the ways of asking differ.

| Response type (`responseType`) | The person gets | The run goes on with |
| --- | --- | --- |
| `approval` | An Approve button, and a Disapprove button when `approvalOptions.values.approvalType` is `double` | `{data: {approved, respondedAt}}` |
| `freeText` | A link to one text box. `messageButtonLabel` and `responseFormTitle` set its words. | `{data: {text, respondedAt}}` |
| `customForm`, not on Telegram | A link to a form of your fields, in `formFields.values` or as JSON in `jsonOutput` | `{data: {<field>: value, …, respondedAt}}` |

In a custom form's answer an empty field is `null`, a number is a number, and
checkboxes and a multiple-choice dropdown are lists. The files of a **File** field are in
the item's binary fields, as in [any form](#form).

- **The first answer counts.** A later one gets `409`, and one after the deadline `410`.
- **Without a limit** the run fails after seven days with `wait.expired`. At a limit you
  set in `options.limitWaitTime.values`, it goes on with the node's input items. [The
  keys](/concepts/chat-trigger/#when-nobody-answers) are those of Respond to Chat.
- **The node fails before it sends** if `server.public_url` is not set, or if the limit
  is past or more than seven days away. So it does in a workflow that another one calls
  and waits for.
- **A crash** right after sending can send the question again. Only the second
  message's links work then.
- `options.appendAttribution`, on by default, adds a line that names KilasFlow.

Gmail asks one address. Send Email uses an `smtp` credential and may ask several.
Telegram shows link buttons, and cannot take the answer inside the chat
(`chatApproval`). An AI agent cannot use these as a tool: use [Human
Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs).

## Triggers a service calls

These have a webhook address of their own and check each delivery themselves.

| Trigger | Who registers the address | How a delivery is checked |
| --- | --- | --- |
| **Telegram** | KilasFlow, on activation. One bot has one webhook, so a second active workflow with the same bot takes the first one's updates. | The secret token KilasFlow gave Telegram |
| **WAHA** | KilasFlow, when *Register this URL with WAHA* is on. Otherwise you enter it in WAHA. | The signature over the body, when the node has a *Webhook HMAC secret* |
| **Slack** | You: activate the workflow, then paste the address as the Request URL on your Slack app's Event Subscriptions page | The app's Signing Secret, in the `slackApi` credential |
| **WhatsApp** | You: activate the workflow, then enter the address and your verify token in the Meta app's WhatsApp configuration | The app secret, in the `whatsAppTriggerApi` credential |

Activate the workflow before you paste an address at Slack or Meta. Their check of the
address is answered for you and starts no run. KilasFlow can register an address only
when `server.public_url` is set. If a service refuses it, the workflow is not
activated or published, and an earlier version keeps running.

### Receiving Telegram updates on a laptop

The Telegram trigger's **Delivery** has two values. The bot token is a `telegramApi`
credential in both. Leave its Base URL empty unless you run [Telegram's own Bot API
server](https://core.telegram.org/bots/api#using-a-local-bot-api-server).

**Webhook**, the default, is the one for production. Telegram needs a public HTTPS
address, so on a laptop put a tunnel in front:

```sh
cloudflared tunnel --url http://localhost:8080   # or: ngrok http 8080
KILASFLOW_SERVER_PUBLIC_URL=https://<the-tunnel-host> make run
```

**Polling** needs no public address, because the server asks Telegram for updates. Every message
starts one run, also when the server restarts. Activating it removes the bot's webhook, and activating
a Webhook trigger again puts it back.

The node on the canvas says when Telegram refuses the token, cannot be reached, or gives the bot's
messages to something else. Each message goes to one receiver only, so give each workflow a bot of
its own. `GET /api/v1/workflows/{id}/triggers` and `kilasflow workflow triggers` say the same.

With [several servers](/operate/deployment/#roles) on one database, one of them asks. If you stop it,
another one takes over within about five seconds. If it dies, that takes about half a minute, and
Telegram keeps the messages until then. A changed credential is used from the next call, within half a
minute.

## Triggers that look for something new

The mail, Google and RSS triggers have no address. While the workflow is active, the
server looks for what is new and starts **one run for each new item**. The runs show
the trigger `poll`.

*Poll times* says when to look, every minute by default. Each row is one rule:

| Mode | Looks |
| --- | --- |
| Every minute, Every hour | At that pace. *Every hour* takes a minute. |
| Every day, Every week, Every month | At an hour and minute, on a weekday or a day of the month. |
| Every X | So many minutes or hours after the last look. |
| Custom | When a cron expression says, such as `0 9 * * 1-5` for weekdays at 09:00. |

The hours are in the [workflow's time zone](#scheduling). A rule that can never run is
refused when you activate the workflow.

- **The first look** comes right after activation. It notes what is already there and
  starts nothing.
- **The pace holds**: every minute is 60 looks an hour. One look can come up to 15 seconds
  early or late.
- **After a restart**, a look that was missed happens once.
- **A look that fails** shows [on the trigger](/guides/test-and-debug/#a-trigger-that-starts-nothing)
  and is tried again after 5 minutes, then 10, 20 and so
  on up to 4 hours, or at the next poll time if that is sooner. No item is skipped.
- **Many new items** at once can take several looks, a minute apart.
- **A Gmail Trigger** starts for mail that arrives, and for mail you send to yourself.
  Drafts and other sent mail do not start it. To include them, put `in:sent`,
  `from:me` or `in:drafts` in Search. A workflow that sends mail can then start itself.
- **A Google Sheets Trigger** takes the rows below the last one it knew as new. When one row is
  deleted and another added between two looks, the new one is missed.

A run by hand does not look. It starts with the input you give it.

## Scheduling

A **Schedule** trigger holds one or more rules: every so many seconds, minutes, hours,
days, weeks or months, or a cron expression. Cron takes five fields, or six with
seconds first. Your backend can also schedule a workflow through
[`/api/v1/schedules`](/reference/api/schedules/).

![The settings of a Schedule trigger](../../../assets/guides/node-schedule-light.webp)

- **The time zone** is the workflow's `settings.timezone`, or the server's
  [`execution.default_timezone`](/operate/configuration-reference/#executiondefault_timezone)
  when the workflow has none. A Schedule you add in the editor gives a workflow without one
  the time zone of your browser, and the step says which one it uses.
- **Every 2 days or weeks, or more,** is counted from the first run, and publishing again
  keeps the count. To start on another day or week, use a new trigger. Weeks begin on
  Sunday.
- **Minutes, hours and months** that fit into an hour, a day or a year are the same each time: every 6
  hours is 00:00, 06:00, 12:00 and 18:00, and every 3 months is January, April, July and
  October. Other numbers, such as every 45 minutes or 5 hours, are counted from the last run.
- **The server looks every 15 seconds.** A finer rule fires once a look.
- **After an outage**, a schedule that came due fires once, and then goes on at its
  usual times.
- **Several servers** on one database start each run once.

The item has `timestamp` in the schedule's zone, `scheduledAt` in UTC, and parts such
as `Hour` and `Day of week`.

## Host events

Your backend publishes an event once with `POST /api/v1/events`, and every active
workflow that listens for its type starts. [Start a
workflow](/guides/trigger-workflows/#publish-a-host-event) has the request, the answer
and the retry rules.

Listen with the **Host Event** trigger, or with a trigger from [your own node
pack](/guides/node-authoring/#a-trigger-for-your-own-product). A pack's webhook trigger
takes published events too when the pack declares `hostEvents`. The item is the event,
`{type, payload, occurredAt, eventId}`. A workflow with several listening triggers runs
from the first one whose [filter](#trigger-filters) lets the event in.

## MCP Server Trigger

**MCP Server Trigger** (`kilasflow.mcpTrigger`) offers the tools attached to it to an
[MCP](https://modelcontextprotocol.io) client, such as Claude Desktop, an IDE or
another agent. Attach the tools an AI Agent takes, except Human Review. With an [AI
Agent Tool](/guides/ai-agents/#let-one-agent-give-work-to-another), the client can give
a whole agent a task.

Point the client at the trigger's webhook address. *Authentication* is None, Bearer
auth (an `httpBearerAuth` credential) or Header auth (`httpHeaderAuth`). The [limits and
refusals](#limits-and-refusals) of a webhook hold here too.

The address speaks MCP's **Streamable HTTP**, revisions 2024-11-05 to 2025-11-25, and
keeps no session. The older HTTP+SSE transport is not supported, so a `GET` answers
`405`.

- **Each `tools/list` and `tools/call` is one run**, listed under Executions.
  `initialize`, `ping` and notifications start none.
- **Arguments** are checked against the tool's schema first. The client reads which one
  is wrong, such as `arguments.count: want number, got string`.
- **A tool that fails** answers `The tool failed. Reference: <execution id>` with
  `isError: true`. Open that run and its [AI
  log](/concepts/execution-model/#the-ai-call-log) for the cause. To tell the client
  something, return it as the tool's answer.
- **A workflow that fails or runs too long** is an internal error with the same kind of
  reference. The limit is `webhook.response_timeout`.
