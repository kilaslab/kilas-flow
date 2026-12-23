---
title: Triggers and webhooks
description: The ways a workflow can start, how a webhook gets its address, and the four ways it can answer.
sidebar:
  order: 8
---

Every workflow starts from a **trigger**. You or your backend start it by hand,
an HTTP request comes in, a schedule comes due, your app publishes an event, or
another workflow calls it. Whatever the trigger, the run is checked and recorded
the same way.

A **webhook** is the trigger other systems call over HTTP. KilasFlow gives each
one an address with a long random part, which stays the same and answers only
while the workflow is active. The address is open to the internet, and a Webhook
node with no authentication set runs for anyone who has the address. [Set
one](#authentication-on-the-way-in) whenever the sender can sign in.

## Which trigger to use

A workflow may hold several triggers; each one starts a run of its own. Every
trigger but the Manual Trigger and the Error Trigger needs the workflow to be
active.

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
| **Slack**, **WhatsApp**, **Telegram** and **WAHA** triggers | the service delivers an event: see [Triggers a service calls](#triggers-a-service-calls) |
| **Email (IMAP)**, **Gmail**, **Google Calendar**, **Google Drive**, **Google Sheets** and **RSS Feed** triggers | the server [looks and finds something new](#triggers-that-look-for-something-new) |
| **Error Trigger** | a workflow that names this one as its error workflow [fails](/guides/get-notified/#an-error-workflow-that-calls-your-backend) |
| **When Executed by Another Workflow** | an [Execute Sub-workflow](/concepts/execution-model/#sub-workflows) node calls it |

## The route is opaque, per node, and permanent

`/webhook/{route}` is served outside `/api/v1`, and is deliberately outside the
authentication middleware, because the senders that will call it are third-party
services that cannot present a KilasFlow credential.

A route is 16 bytes from `crypto/rand`, hex-encoded to 32 lowercase characters.
Sixteen bytes is far beyond guessable, and an unguessable route is a meaningful
defence for an endpoint that is very often unauthenticated.

It is minted **per trigger node**, keyed by tenant, workflow and node, on the
first read of the workflow's addresses (`GET /workflows/{id}/webhooks`) or on
its first activation, whichever comes first, and then reused forever. Minting on
a read is what lets a sender be configured before the workflow is ever
activated: the address is idempotent, and a read writes only the route row,
never a binding, so reading an address cannot make an inactive workflow answer.
Reuse is the whole point: a route minted per activation would change the public
URL every time a workflow was deactivated and reactivated, breaking every sender
already configured against it. The route row therefore outlives the *binding*,
which exists only while the workflow is active.

Because the route already carries the tenant implicitly, no tenant identifier
appears in the URL and the sender learns nothing about the installation from it.

## The path label is never an address

A request is matched by method and route, and by nothing else. The `path` an
author gives a webhook node is display metadata: what the editor shows, and the
pattern a request's trailing `:param` segments are matched against. It is not
unique, since two tenants that import one template hold the same path. So it
cannot say which workflow a request is for, and a request that names only a path
matches nothing and gets the same 404 as any other miss.

A binding that has no minted route, which only a database that predates routes
holds, is given one when the server boots, by the `webhook_route_backfill`
migration. Its address therefore changes from `/webhook/<label>` to
`/webhook/<route>`; read the new one with `GET /workflows/{id}/webhooks`. Some
triggers register their own address with the sender when the workflow is
activated: Telegram's `setWebhook`, whose secret is derived from the route, and
WAHA. Those have to be activated again so the sender is given the new address.

## Every miss looks identical

An unknown route, an inactive workflow, a deleted workflow, a workflow that was
never activated, and a request with the wrong method all return exactly the same
answer:

```
HTTP/1.1 404 Not Found
Content-Type: application/problem+json

{"title":"Not Found","status":404,"detail":"No active workflow is bound to this webhook."}
```

The reason is stated in the handler: answering both the same way keeps the
endpoint from confirming which workflows exist. An endpoint that distinguished
"no such route" from "that route exists but is inactive" would be an oracle for
enumerating a customer's workflows.

What makes this structurally honest rather than a cosmetic flattening is that the
different cases genuinely *are* the same case at the storage layer. Bindings
exist only for active workflows, so routing never has to ask whether a workflow
is active: an unroutable workflow has no row. And the HTTP method is part of the
lookup's `WHERE` clause, so a wrong method literally produces "no row found"
rather than being detected and then deliberately disguised.

One answer is not a miss: while the server cannot reach its database it cannot
look a route up, so every address, bound or not, gets `503` with `Retry-After`.
Nothing was accepted, and the sender should send the request again.

## Bounds

| Bound | Default | Config key |
| --- | --- | --- |
| Request body | 1 MiB | `webhook.max_body_bytes` |
| Request with [files](#files-in-a-request) the trigger receives | 32 MiB | `webhook.max_upload_bytes` |
| Response wait | 30 s | `webhook.response_timeout` |
| Duplicate-delivery window | 5 minutes | not configurable |
| Runs waiting per tenant | 10,000 | `execution.max_queued_per_tenant` |

An oversized body is `413`, not a truncated read. So is any other failure to
read the delivery, since the handler maps every error from that step to the same
status. Only a request with files the trigger receives gets
[a status for each reason](/concepts/api-endpoints/#files). A workflow that does not
finish inside the response timeout gets `504`; the execution keeps running, only the
synchronous answer is abandoned.

Where the server that receives a delivery also runs workers and has a place free,
the delivery [does not wait for a worker](/concepts/execution-model/#running-is-asynchronous-always).
If the database cannot store its run, the sender gets `503` with `Retry-After: 1`
and nothing has run, so sending it again is safe.

When a delivery has to wait and the tenant already has as many runs waiting for a
worker as `execution.max_queued_per_tenant` allows, it is `429` with
`Retry-After: 30` and nothing is queued. The check comes before the delivery
identifier is claimed, so the sender's retry of the same delivery runs once
the backlog drains instead of being answered as a duplicate. An MCP Server
Trigger refuses a tool list or tool call the same way and still answers the
handshake. Polling triggers, Telegram's included, are never refused. Workflows
started [in the background](/concepts/execution-model/) wait in the same queue
and count toward the same bound.

A caller held for the workflow's answer is not cut off when the server shuts
down. Event streams and other requests are released at the signal, but a held
webhook keeps waiting through `server.shutdown_timeout`, and gets the run's real
answer if the run finishes in time. It stops waiting a quarter of that window
(at most one second) before the window ends. If the run has not answered by
then, or the shutdown interrupted it (it settles `cancelled`), the caller gets
`503` with a problem body rather than the generic `500` of a failed run. A caller that hangs up is never
answered. The `503` carries no `Retry-After`, because the delivery was accepted
and its run may still finish: a sender that retried on its own would run the
workflow a second time unless it sets a delivery ID.

A delivery the shutdown reaches before it is accepted is answered the other way:
`503` *with* `Retry-After: 5`. That is one that arrives after the signal on a
connection that was already open, or one still being read and checked when the
signal comes. Nothing was claimed or queued for it, so the retry, to another
instance or to this one once it is back, runs it exactly once. Routing and
authentication finish whatever the signal does, so a stop is never answered as a
`404` for a route that exists or a `500`, and it is not logged as an error. A
caller that hangs up before its delivery is accepted gets nothing, and nothing is
kept for it. Accepting a delivery takes its duplicate claim first and stores its
execution second, on a context neither the signal nor a hang-up can end. The
claim is marked pending and names the execution that is to be; the mark goes in
the same transaction that stores the execution. So if the server or the database
dies in between, the sender's retry finds a pending claim and queues the
delivery under the name it holds, which only one request can do. Without that,
every retry in the window would be answered as a duplicate of a run that does
not exist. (A chat message or request that brings files is the exception: its claim names
no execution until there is one.) A published event's claim works the same way.

The five-minute deduplication window is a constant rather than a setting because
it has to outlast the *sender's* whole retry sequence, and those are known
quantities: WAHA retries fifteen times at two-second intervals, so thirty seconds
of retrying needs comfortably more than thirty seconds of memory. A trigger names
the header carrying the delivery identifier, and the claim on it is taken
*before* the execution is queued, so a duplicate never becomes a second run.

## Four ways to answer

The trigger's `responseMode` parameter decides what the caller gets back.

**Immediate** (the default) acknowledges without waiting, with n8n's own body:
`{"message":"Workflow was started"}`. Four options change that answer.
`options.responseCode` sets the status (100–599, otherwise `200`), and the
legacy top-level `responseCode` is read too, so a workflow saved either way keeps
answering with the code it was configured for. `options.responseHeaders` adds
headers, in n8n's `{entries: [{name, value}]}` shape or as a plain map; a name on
two rows [is sent twice](#one-header-several-times), in n8n's shape only
`Set-Cookie`.
`options.responseData` sends that text instead of the JSON body, as
`text/html; charset=utf-8`, which is what n8n's own HTTP layer does with a
string. Like every webhook answer, it renders
[sandboxed](#responses-render-sandboxed). `options.noResponseBody` sends the
status with no body at all. This is the right mode for anything that will take
longer than the sender's own timeout.

**Last node** waits for the run and returns the last node's data as the body.
"Last" means the highest-sequence node run that succeeded and produced items,
with a skipped node and an empty node both passed over, though never as far back
as the trigger, unless the trigger is all that ran: its data is the caller's own
request. The trigger's `responseData` parameter picks the shape: the default is
the first item as a JSON object, `allEntries` is always a JSON array (including for one item, and `[]` for none), and
`noData` sends the configured status with an empty body. That is n8n's own "No
Data", and deliberately not a `204`, because the option is about the body rather
than about the status. Two answers come from the platform rather than the
workflow: a successful run whose last node produced nothing gets n8n's own
`500 {"message":"No item to return was found"}` instead of an echo of the
trigger's request data, and a run that did not succeed gets
`500 {"message":"Error in workflow"}`. That message is deliberately generic,
because the caller is whoever found the URL, and the specific failure used to
name nodes and quote the upstream's own error text. This mode used to write
KilasFlow's own `{executionId, status, data}` envelope instead, which meant an
imported workflow configured for `lastNode` returned `200` and handed its caller
the wrong body with nothing reporting it.

**Respond node** answers when the Respond to Webhook node runs. Its `statusCode`,
`headers` and `body` are the answer, and if it set no `Content-Type` the handler
picks `application/json` when the body parses as JSON and
`text/html; charset=utf-8` otherwise. A node set to respond with a **binary
file** publishes the file's reference rather than a body, and the handler
streams the stored bytes with their exact `Content-Length`. The file is sent
as `Content-Disposition: attachment` (with its name when it has one) unless the
node sets that header itself. This needs binary storage on the process that
holds the caller as well as on the worker, and in a split API and worker
deployment `binary.root` must be storage both kinds of process share (a shared
volume), not a directory local to each. A process without binary storage
answers a generic `503`, and a file it cannot read a generic `500`; the reason,
with the execution id, goes to the server log. Two headers are not the node's to set:
`Content-Security-Policy` and `X-Content-Type-Options` are replaced by the
[sandbox](#responses-render-sandboxed) whatever the node wrote. The answer travels as an event the node
publishes, so the caller is answered at that moment and **the rest of the
workflow keeps going**: a Slack or WhatsApp webhook has about three seconds to
acknowledge, and a workflow that acknowledged before doing slow work used to
time out, be retried, and duplicate its side effects. Events already retained
for the execution are replayed to the waiter, so a response published before
anything subscribed is not missed. A run that finished successfully without
reaching a Respond node is answered `200` with an empty body, which is n8n's own
answer; a run that failed is answered `500 {"message":"Error in workflow"}`. A
Respond node counts as not reached when the branch before it delivered no items.
A lookup that matches nothing is the usual case. Always Output Data on the
Respond node does not change this, because a node that receives no items does
not run, as in n8n. For an endpoint that must answer JSON either way, set Always
Output Data on the node whose empty result would stop the branch. That node then
hands on one empty item, and the Respond node answers with `{}`.

**Filtered** is not a mode but is worth knowing about. A trigger restricted to
certain event types answers `200 {"filtered": true, …}` for an update it was
restricted away from. Filtering is not verification and the answer is different
on purpose: the delivery was received correctly and deliberately not acted on, so
the sender is told `200` and stops retrying.

### One header several times

A header list, of a trigger or of a Respond to Webhook node, may hold a name on two
rows, and the answer then carries that header twice. `Set-Cookie` needs it: a login
that sets a session and a refresh cookie sends two. In the document the values are a
list under the name:

```json
"responseHeaders": {
  "Set-Cookie": ["session=…; Path=/; HttpOnly", "refresh=…; Path=/v1/refresh; HttpOnly"]
}
```

A list of numbers or objects is one value, sent as JSON. Headers that hold one value
are sent once, with the value of the last row:
`Content-Type`, `Content-Length`, `Content-Disposition`, `Location`, `ETag`,
`Access-Control-Allow-Origin` and others like them. The security headers KilasFlow
sets itself stay as they are, however often a workflow names them.

n8n sends only the last value of a header listed twice. An import keeps that value,
and for `Set-Cookie` every one of them, which its report says. An export writes them
all and says that n8n will send the last.

### Trigger filters

The Webhook trigger, the Host Event trigger and every pack trigger carry an
optional **Only run when** parameter (`triggerFilter` in the document). It takes
the same conditions IF and Filter use, and its expressions read the trigger
item, so `{{ $json.body.channel }}` means what it means in the first node after
the trigger. The filter runs before anything is queued: an event it does not
admit creates no execution, takes no queue slot and writes no execution
history.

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

A webhook delivery the filter refuses is answered
`200 {"filtered": true, "reason": "the event did not match the trigger filter"}`
and counted under the `filtered` outcome of the webhook request metric. A
filter that cannot be evaluated (a strict type check that refuses the value, for
example) also filters the event out, and the reason says why. Leave the
parameter empty to run for every event.

## Responses render sandboxed

A webhook answer is served from the instance's own origin, the same one as the
dashboard, the API and every embedded editor. A workflow writes it: a Respond to
Webhook node chooses the body, the headers and the `Content-Type`, and a
trigger's `responseData` goes out as `text/html`. Left alone, a script in that
page would run *as the instance*, with its cookies and a same-origin view of its
API.

So every response under `/webhook/` carries

```
Content-Security-Policy: sandbox allow-downloads allow-forms allow-modals allow-popups allow-popups-to-escape-sandbox allow-scripts
X-Content-Type-Options: nosniff
```

The sandbox deliberately omits `allow-same-origin`, so the browser gives the
page an opaque origin (`null`): to the instance it is a page from some other
site. A returned page keeps working: its script runs, it can load scripts,
styles and images from anywhere, its forms submit and its links open, and a
popup leaves the sandbox so a "continue to payment" link opens the real site.
What it loses is everything tied to an origin: it cannot read the instance's
cookies, its requests to the instance are cross-site (so no `SameSite` session
cookie travels and the embed boundary refuses them), `localStorage` and
`sessionStorage` throw, and a call to another webhook on the same instance is a
cross-origin request from `null`, answered under that trigger's
`allowedOrigins`.

The headers are forced at the moment the response is written, after the
workflow's own headers, so a workflow cannot weaken them: a
`Content-Security-Policy` it sets, `allow-same-origin` or otherwise, is
replaced, not combined. Every other header it sets is still its own.

They go on every answer, JSON and the platform's own refusals included, not
only on the ones that look like HTML. The workflow picks the `Content-Type`, and
SVG and XML run script as readily as HTML does, so "is this a page" is not a
question the handler can answer for it; a policy on a response the browser does
not render as a document is ignored, so an API caller sees no difference. The
one visible cost is that a browser will not render a PDF inline under a sandbox,
which is why a Respond to Webhook binary response is sent as an attachment
unless the node sets its own `Content-Disposition`.

A form trigger's hosted page is KilasFlow's own markup around labels the
workflow wrote, and so are the refusal and thank-you pages that answer its
submission. Those labels are escaped, and the page carries a stricter policy on
top:
`default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; sandbox allow-forms`.
It needs no script, so it gets none; it loads nothing but its inline stylesheet;
and the one thing the sandbox grants is the form submission the page exists for,
which arrives with `Origin: null` like any other post from a sandboxed page.

What a person filling a form in meets:

- **A required field left out** brings the form back (400) with the answers kept,
  the field marked and its name linked at the top. A password is not repeated and
  a file has to be chosen again. Nothing runs.
- **The answer is a page.** With `responseMode: lastNode` a browser reads that the
  form was submitted, or that the workflow behind it did not finish. A program that
  posts the form without asking for `text/html` still reads the last node's data.
- **The server's own words follow the browser's language**, English or Indonesian.
  Titles, labels, options and messages are shown as the author wrote them, and the
  default button ("Submit") counts as the server's.
- **Sending twice** starts one run. Every copy of the page carries a one-time value,
  so a second press of the button, or a reload of the thank-you page, is answered
  with the same page as the first and starts nothing. It is remembered for 24
  hours, by every server process on the database. Opening the form again, or
  going back and changing an answer, is a new submission. So is every post from a
  program that sends no such value.
- **A form whose workflow is switched off** opens a page that says so (404). Every
  other caller gets the same uniform 404 problem document as before.

## Multi-page forms

A form trigger can be followed by Form nodes (`kilasflow.form`, n8n's "Next Form
Page" and "Form Ending"). Each page suspends the run as a durable wait, and the
page it rendered is stored with the wait, so the HTTP side serves exactly what
the run resolved and evaluates nothing itself.

- **One address per page.** A page is served at `/form-waiting/{token}`, where
  the token is that wait's own single-use resume token: 128 random bits, stored
  only as its SHA-256, scoped to the one execution and spent by the submission.
  The run can read it as `$execution.resumeFormUrl`. A token that names any
  other kind of wait (an approval, a webhook, a timer) answers 404, so the
  address is not a way to probe for them. The reverse holds too:
  `/resume/{token}` refuses a form page's token (404, `wait.form_page`), so a
  form filler cannot skip the page's checks, replace what an ending passes on,
  or read the run's ids from it. A waiting run's `resumeUrl` in the API is its
  form page.
- **One browser, one run.** When the workflow has Form pages (or a Wait set to
  resume on a form with fields of its own, which n8n's form trigger also counts
  as its next page), submitting the trigger's page waits for the run to reach
  its first page (up to `webhook.response_timeout`) and answers with a `303` to
  it; each page's submission does the same for the next. A run still working
  when the bound passes answers with a page that says so and asks again by
  itself, with no script, until the next page is there: every two seconds at
  first and every ten later on. After ten minutes the person reads the
  acknowledgement instead. It asks at the spent token, which follows to wherever
  the run stopped, until the spent page's own deadline. After that it leads
  nowhere. The trigger's own first submission has no token, so it is sent on to
  an address made for it: the run and the time, sealed with a key every server
  of the installation derives. It answers only that question, for ten minutes,
  and then with the acknowledgement. A run that ends without an ending answers
  with a confirmation, or with "Problem submitting response" if it failed. A run
  that is no longer stored counts as one that ended well. One run is asked about 30 times a minute at
  most, whatever the number of open tabs; past that the same page answers `429`
  and asks again ten seconds later.
- **A short pause in between.** A Wait of up to two minutes between two pages,
  or before the ending, keeps the person on the same page that asks again, and
  then shows the next page or the ending. Its requests are short and timed by
  the pause, so nobody holds a connection open. After ten minutes of pauses in
  a row, for a longer one, and for a pause that no page of the form comes after,
  the person reads the acknowledgement at once. So they do when the run comes
  from a pause to a Wait set to resume on a form: that form is taken for somebody
  else's, such as a manager's. A run that comes straight to it, with no pause
  since the page they submitted, still takes them there.
- **Spent pages stay spent.** A second submission of a page (a double click,
  the back button) resumes nothing; it is sent on to where the run is now.
- **The ending.** Showing an ending lets the run go on with the items that
  reached it. A reload within five minutes shows the ending again. If nobody
  arrives to see it, it passes through after five minutes, so an abandoned
  browser never fails a finished form. If the run is stopped before anybody
  opened the ending, the person reads "Problem submitting response" there, since
  what the ending says may not be so. A redirect ending follows only an
  absolute `http` or `https` address.
- **The same page model.** Every page is KilasFlow's own markup under the
  policy above, with every value escaped. A Custom HTML field is shown as its
  text only: its tags are removed and the contents of `script` and `style` are
  dropped. A hidden field on a page after the first submits the value the run
  rendered, whatever the browser posts under its name. Pages send
  `Referrer-Policy: no-referrer`, so a redirect ending's destination is not told
  the page's address. A page is refused to an embed session, as `/resume` is.

A Wait node set to resume on a form uses the same pages: with fields of its own
it is served at `$execution.resumeFormUrl` and the submission becomes its
output. A form trigger in the same workflow sends the person on to it, unless
the run paused on the way. A form Wait meant for somebody else belongs in a
workflow its own link reaches, not behind a form trigger, exactly as on n8n.

### Send and wait

The Gmail node's **Send and Wait for Response** (n8n's `sendAndWait`) uses the
same pages for a question answered by mail. It mails one recipient the message
with links to the run's own page, `$execution.resumeFormUrl`, and parks the run
on it. The links share the page's guarantees: unguessable, scoped to the one
execution, and spent by the first answer.

- **Approval** (`responseType: approval`) mails an Approve link, and with
  `approvalOptions.values.approvalType: double` a Disapprove link before it.
  Opening a link records nothing: the page shows the question and the button
  for the choice the link named, and only that button's `POST` records it. Mail
  security scanners fetch the links in a message before anyone reads it, and
  both links share one single-use wait, so a decision recorded on `GET` would be
  whichever link a scanner fetched first. A page with no Disapprove link refuses
  a posted disapproval. The run resumes with one item,
  `{data: {approved, respondedAt}}`, n8n's shape.
- **Free text** (`responseType: freeText`) mails one link (`messageButtonLabel`,
  default "Respond") to a page with one required text box, titled
  `responseFormTitle` (default: the subject). The run resumes with
  `{data: {text, respondedAt}}`.
- **Custom form** (`responseType: customForm`) mails the same one link to a
  page of your own fields: `formFields.values` rows, as a Form page declares
  them (`defineForm: fields`), or a JSON array of them in `jsonOutput`
  (`defineForm: json`). Opening it records nothing; a submission missing a
  required field is refused and the run keeps waiting; a hidden field keeps
  the value the run gave it. The run resumes with
  `{data: {<field>: value, …, respondedAt}}`: every field under its label (or
  its `fieldName` when it has one), `null` when left empty, a number field as
  a number, checkboxes and a multiple-choice dropdown as a list. A form with no
  fields, or with a field type the hosted form does not draw, is refused
  before the mail is sent.
- **Once.** A second answer, on either link, is refused with "already answered"
  (`409`) and the run keeps the first. After the wait's deadline the page
  answers `410`. The person answering is never sent on to the run's later
  pages, and a form trigger's submitter is never sent on to a send-and-wait
  page: it is the mail recipient's to answer.
- **Limit.** `options.limitWaitTime.values` (`limitType` `afterTimeInterval`
  with `resumeAmount` and `resumeUnit`, or `atSpecifiedTime` with
  `maxDateAndTime`) holds the wait as a timer: at the limit the run goes on with
  the node's input items, as n8n's does, and an answer before it ends the wait
  early. Without a limit, where n8n waits for ever, the wait is given the
  longest a wait may last here, seven days: a mail nobody answers in that time
  fails the run with `wait.expired`, and its links answer `410`. Set a limit
  to go on with the input items instead. A limit already passed, or past the
  seven-day maximum, is refused before the mail is sent.
- **Refused before sending.** The node sends nothing, and fails the run,
  when the server has no public URL (`server.public_url`): the page's address
  would be a bare path, and a link that names no server opens nothing. It also
  refuses inside a called sub-workflow, which cannot wait; put the Send and
  Wait in the calling workflow.

The mail is HTML, with the message escaped and its line breaks kept, sent once
for the node and read against its first item. `options.appendAttribution`
(default on) adds a "sent automatically with KilasFlow" line to the mail and the
page. With several items, or with **On Error** set to continue, it still asks
once. If the server stops between sending the mail and saving that it did, the
question goes out a second time, and only the second mail's links work. A Send and Wait cannot run as an agent's tool; to have a person approve
what an agent does, use [Human Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs).

The **Send Email** node has the same operation over SMTP, for any mailbox. It
sends from its From address with an `smtp` credential, takes several recipients,
and the first of them to answer decides.

The Telegram node's **Send and Wait for Response** (`pack.telegram`, message
`sendAndWait`) works the same way, with the chat in place of the mail: one
`sendMessage` to `chatId`, in Telegram's Markdown with link previews off, whose
inline keyboard is one row of URL buttons to the same page: Decline then Approve
(default labels `❌ Decline` and `✅ Approve` when `approvalOptions.values` is
set, a bare `Approve` when it is not), or one button to the free-text page. The
attribution is an italic line under the message. The buttons open the page, so
Telegram's link preview or a scanner fetching them records nothing either. n8n's
**Approve Within Chat** (`chatApproval`, callback buttons answered through the
bot's own webhook) is not supported, and is refused when the workflow is
validated.

## Authentication on the way in

A trigger may require basic auth, a fixed header, or a JSON Web Token, checked
against a stored [credential](/concepts/credentials/) with a constant-time
comparison. The [MCP Server Trigger](#mcp-server-trigger) also offers a bearer
token (`bearerAuth`, an `httpBearerAuth` credential), which is what MCP clients
send. There is also HMAC signature verification for triggers that declare
it, with a missing or empty signature counting as a refusal.

The JWT mode (`jwtAuth`) reads a `Bearer` token from `Authorization` and verifies
it with the key material its credential holds: a shared passphrase for the HS
algorithms, a PEM public key for RS, PS and ES. The algorithm comes from the
credential, never from the token's own header. The header is compared against
it, and an algorithm the credential did not name is refused before the token is
even read, which is what closes algorithm confusion. `exp` and `nbf` are
honoured when the token carries them, and a token with no `exp` never expires,
matching n8n's own `jwt.verify`. A verified payload reaches the workflow as
`jwtPayload` on the item, so an imported workflow reading `$json.jwtPayload.sub`
sees who the caller is.

The status split is the caller's fault against the endpoint's: a missing, forged
or expired token is `401`, while a credential that cannot verify anything
(missing key material, an algorithm this server does not verify, a key type that
disagrees with the algorithm) is `500`, because the fault is the endpoint's
configuration rather than the request. The `WWW-Authenticate` challenge is sent
only for basic auth, since a browser prompt is not how a header or JWT caller
answers a refusal.

Verification happens in the handler, before an execution exists. A signature
check belongs there rather than inside the workflow: a request that fails it
should never become an execution.

The failure mode is closed. A webhook configured to authenticate but unable to,
because its credential is missing or unreadable, refuses the request. Failing
open would silently publish an unprotected endpoint.

## Limiting who may call

These are under the Webhook node's *Options*, except the first two.

| Setting | What it does |
| --- | --- |
| **Allow Multiple HTTP Methods** (`multipleMethods`, `httpMethods`) | One address answers every method you pick. A method that is not picked gets the uniform `404`. |
| **Delivery ID Header** (`deliveryIdHeader`) | The header in which the sender names each delivery. The same value within five minutes is answered `{"duplicate": true, …}` and runs nothing. |
| **Allowed Origins (CORS)** (`allowedOrigins`) | The sites whose pages may read the answer, separated by commas, spaces or line breaks. `*` is the default. It is the browser that enforces it, so it does not stop a request from running. No `Access-Control-Allow-Credentials` is sent, so a page on another origin cannot use cookies. |
| **IP Allow-list** (`ipWhitelist`) | Addresses and CIDR ranges that may call; anybody else gets `403`. It checks the address the connection came from and does not trust `X-Forwarded-For`, so behind a reverse proxy enforce the list there. |
| **Ignore Bots** (`ignoreBots`) | A request whose `User-Agent` names a crawler, a link preview or `curl` gets `200 {"filtered": true, …}` and runs nothing. |

## Requiring authentication on every trigger

A deployment can refuse unauthenticated deliveries outright with
`webhook.require_auth` (environment: `KILASFLOW_WEBHOOK_REQUIRE_AUTH`). It is
off by default, so nothing changes until an operator sets it, and it is a
posture for the whole process rather than a per-workflow switch.

With it on, a delivery to a trigger whose authentication mode is `none` is a
`403` whose body names the workflow and the fix:

> This deployment requires webhook authentication (webhook.require_auth) and
> workflow `<workflow id>` does not authenticate this trigger. Set the trigger
> node's Authentication to Basic auth, Header auth or JWT auth and attach a
> credential, then activate the workflow again.

An [API endpoint](/concepts/api-endpoints/) has a public address, so its refusal
names the fix but not the workflow.

A trigger that checks its own senders counts as authenticated without an
`authentication` mode: Telegram's secret-token header, the Slack and WhatsApp
triggers' signatures (which have no unverified mode at all), and a pack
trigger's HMAC over the raw body. The pack trigger counts only while it actually
holds a secret to check against, since one with no secret verifies nothing. An
IP allow-list does **not** count: it restricts by network address rather than by
credential, and the peer address is a proxy's wherever one sits in front. A
caller outside the allow-list is refused by the address check first, so the
workflow id is never handed to a caller that check already rejected.

The hosted page of a form trigger faces the same gate as its submission: with
the flag on, an unauthenticated form is neither served nor accepted. A CORS
preflight is not gated: it cannot carry a credential, and refusing it would
break the browser flow the route exists for. The check happens at delivery time,
so a workflow with an unauthenticated trigger still activates and is refused
when it is called; refusing it at activation instead is a follow-up.

The boot log states the posture either way:

```
msg="inbound webhooks require authentication" require_auth=true
msg="inbound webhooks accept unauthenticated deliveries unless the trigger sets its own authentication" require_auth=false enable_with=KILASFLOW_WEBHOOK_REQUIRE_AUTH=true
```

## Shapes: what the trigger emits

A trigger decides the shape of the item it produces. The Webhook and API
Endpoint nodes emit `n8nCore`, which matches what n8n's own webhook node emits,
so an imported workflow's expressions resolve against the field names they were
written for:

| Field | What it holds |
| --- | --- |
| `body` | The decoded body, by its `Content-Type`: a JSON value, the fields of a form (a repeated field is a list), an XML document as an object, or text. For a file, see [below](#files-in-a-request). |
| `headers` | The request headers, with lower-case names. |
| `query` | The query string. |
| `params` | The path parameters. Name them in the node's *Path*, such as `orders/:id`, and call the address with the values after the route: `/webhook/<route>/42` gives `{"id": "42"}`. Only the end of the path has to be given, and a literal segment has to match. Without any it is an empty object. |
| `webhookUrl`, `executionMode` | The address that was called, and `production`. |
| `jwtPayload` | The claims of the JWT the trigger verified. Absent otherwise. |

### Files in a request

An [API endpoint](/concepts/api-endpoints/#files) always hands a file to the
workflow as a file. A Webhook node does so when you turn on **Receive Files**
(`receiveFiles`) under its *Options*. The file is then in the binary property named
after its form field, such as `photo`, or in `data` when the whole body is the
file, and `body.photo` says its name, type and size. The names, the limits and
everything else are as described there. **File Property Prefix**
(`binaryPropertyName`) names the files of a form with a prefix and a number
instead: with `doc` they are `doc0`, `doc1` and so on.

With *Receive Files* off, the default, the contents are inside the item:
`body.photo` is `{fileName, mimeType, fileSize, data}` with `data` in base64. The
item is stored with the run, and the request may be no larger than
`webhook.max_body_bytes`. Turning the option on changes what the workflow reads, so
adapt the nodes that use `body.photo.data`.

A webhook imported from n8n has *Receive Files* on, because n8n's Webhook works
that way.

A [form](#form) makes the submitted fields the item itself (`formSubmission`). A
pack trigger names its shape: `bodyAsItem` makes the parsed body the item, and
`envelope`, the default, carries `method`, `path`, `headers`, `query`, `body` and
`contentType`.

The delivery is recorded exactly as it arrived, headers included, because the
stored record *is* the input the run executes on: a workflow reading its own
`headers['x-api-key']`, or a cookie, sees what the caller sent rather than a
placeholder. Redaction belongs to the surfaces that hand a record back instead.
API responses, the live feed and the inspector pass the payload through one rule
that normalises header names and withholds credential keys, so a reader never
sees them even though storage holds them. That is a storage-posture fact, not a
detail: see [the security page](/operate/security/) for what it means for
backups and dumps.

The answer of a **Respond to Webhook** node works the same way: the caller gets a
cookie or a token exactly as the workflow wrote it, and whoever reads the run sees
`[redacted]`. An answer made of the **last node**'s data does not: it is read back
from the run, so a field named `token` or `password` in it reaches the caller as
`[redacted]`. Hand out a token with a Respond to Webhook node.

One header is the exception. A trigger using **Header auth** has just compared
the header its credential names against the shared secret, and that name is
whatever the credential says, `X-Hook-Pass` as readily as `X-Api-Key`. So the
read-side rule, which knows common header names, cannot be relied on to
recognise it. That header is replaced with `[redacted]` by the credential's own
name before the delivery is stored. The key stays, so a workflow can still see
the header was sent; the value is gone from storage, backups and the execution
view alike.

## Which node types can bind a route

A node type binds an inbound path only if its definition carries a `Webhook`
declaration. Before that declaration existed, exactly one node type could
receive requests and it was named at composition. A Telegram or WAHA trigger
could be registered, placed on a canvas, saved and activated, and would never
receive a request. No error; just an active workflow that was unreachable.

The declaration names the *parameter keys* holding the path and the method rather
than literal keys the extractor knows, so a trigger whose path lives under
`chatPath` still binds. A trigger with no path parameter at all declares a static
path, which is what a node whose route is entirely minted needs.

A trigger may also declare a `LifecycleID`, which is how it registers itself
with the service that will deliver to it. It tells Telegram where to send
updates, for instance. Every declared lifecycle is verified to have an
implementation bound at startup, so a trigger declaring a hook nobody registered
fails at boot rather than silently never registering at its first activation.

Self-registration needs `server.public_url`. With it unset, self-registration is
disabled rather than guessing an address, because a bot registered against a
wrong address receives nothing and reports success.

## There is no separate test URL

n8n distinguishes a test webhook URL from a production one. KilasFlow does not:
there is exactly one inbound surface, and a route is the same URL whether you are
testing or not.

To try a workflow without a sender, press Execute: for a workflow that starts at
a webhook the editor asks for a sample request as JSON and runs the workflow as
it is on the canvas with that as the trigger's item. Nothing has to be active.

For Telegram there is also a delivery mode for a laptop. A webhook needs a public
HTTPS address; polling calls `getUpdates` from this process instead, which is how
you test on a laptop. It runs in one process only and is not for production.

### Receiving Telegram updates on a laptop

The Telegram trigger has a **Delivery** parameter with two values, and which one
you want depends on whether the machine has a public HTTPS address.

**Webhook** is the default and the only one for production. Activating the
workflow calls `setWebhook` with the workflow's own URL, the updates you
selected and a secret derived from the bot token and the route. The URL is built
from `server.public_url`, so that has to be the address Telegram can reach.
Telegram returns that secret in `X-Telegram-Bot-Api-Secret-Token` on every
delivery and the endpoint refuses anything that does not match, so a leaked URL
is not enough to inject updates. Telegram accepts only HTTPS; activation says so
by name rather than passing along the Bot API's own error.

Publishing a revision from the version panel registers its triggers the same
way, so going back to an older revision also brings back the deliveries that
revision needs. When the service refuses, the revision is not published and the
one that was running keeps running.

To use it from a laptop, put a tunnel in front:

```sh
cloudflared tunnel --url http://localhost:8080   # or: ngrok http 8080
KILASFLOW_SERVER_PUBLIC_URL=https://<the-tunnel-host> make run
```

**Polling** needs no public address at all. The server calls `getUpdates` in a
long poll for as long as the workflow is active, and everything downstream of
the update is identical: same item shape, same restriction filters, same
downloads. Two things to know: it runs in **one process**, so it is wrong for a
deployment running several workers, and Telegram refuses `getUpdates` while a
webhook is registered. So activating a polling trigger deletes the webhook
first, and re-activating a webhook trigger puts it back.

Either way the bot token is a `telegramApi` credential. Its Base URL field is
normally empty; set it only if you run [Telegram's own local Bot API
server](https://core.telegram.org/bots/api#using-a-local-bot-api-server).

## Form

The **Form** trigger (`kilasflow.formTrigger`) serves a page at its webhook
address and starts the workflow when somebody submits it. Add a row for each
field under *Form Fields*: text, email, number, date, dropdown, checkboxes, radio
buttons, textarea, password, file, a hidden field, or Custom HTML, of which only
the text is shown.

The item is the submission, with each value under its field's label, plus
`submittedAt` and `formMode`:

```json
{
  "Name": "Ada",
  "Age": "33",
  "Tags": ["a", "b"],
  "CV": { "fileName": "cv.txt", "mimeType": "text/plain", "fileSize": 5, "data": "aGVsbG8=" },
  "submittedAt": "2026-12-23T04:49:07Z",
  "formMode": "production"
}
```

- Every value is text, a number field's too: `{{ Number($json.Age) + 1 }}`.
  Checkboxes and a multiple-choice dropdown give a list when several are picked
  and plain text when only one is: `{{ [$json.Tags ?? []].flat() }}` is a list
  either way.
- A file is inside the item, in base64, so it counts toward
  `webhook.max_body_bytes` (1 MiB by default). It is not attached as a file;
  Convert to File, *Operation* **Move Base64 String to File**, makes one of it
  from the field `CV.data`.
- *Authentication* is None, Basic auth or Header auth, and the page asks for it
  as the submission does.

Put [Form nodes](#multi-page-forms) after it for more pages and a last screen.
Each page's output holds that page's fields only, so read an earlier page by its
node: `{{ $('Form').item.json.Name }}`.

## Triggers a service calls

These have a webhook address of their own and check every delivery themselves.
What differs is who tells the service the address:

| Trigger | Who registers the address | How a delivery is checked |
| --- | --- | --- |
| **Telegram** | KilasFlow, on activation. One bot has one webhook, so a second active workflow with the same bot takes the first one's updates. | The secret token KilasFlow gave Telegram |
| **WAHA** | KilasFlow, when *Register this URL with WAHA* is on; otherwise you enter it in WAHA | The signature over the body, when the node has a *Webhook HMAC secret* |
| **Slack** | You: activate the workflow, then paste the address as the Request URL on your Slack app's Event Subscriptions page | The app's Signing Secret, in the `slackApi` credential |
| **WhatsApp** | You: activate the workflow, then enter the address and your verify token in the Meta app's WhatsApp configuration | The app secret, in the `whatsAppTriggerApi` credential |

Slack's and Meta's own check of a new address is answered for you and starts no
run, so the workflow has to be active before you paste the address. A
self-registered address needs `server.public_url`.

## Triggers that look for something new

The mail, Google and RSS triggers have no address. While the workflow is active
the server asks the mailbox, file, calendar, sheet or feed for what is new, and
starts **one run for each new item**. The runs show the trigger `poll`.

*Poll Times* says when to look. With none it is every minute. Each row is one
rule, and the server looks at every time that any of them names:

| Mode | Looks |
| --- | --- |
| Every Minute, Every Hour | At that pace. *Every Hour* takes a minute. |
| Every Day, Every Week, Every Month | At an hour and minute, on a weekday or a day of the month. |
| Every X | So many minutes or hours after the last look. |
| Custom | When a cron expression says, such as `0 9 * * 1-5` for weekdays at 09:00. |

Hours are in the workflow's time zone, or in `execution.default_timezone` when it
has none. A rule that can never run is refused when you activate the workflow.

- **The first look** comes right after activation, whatever the rules say. It
  only notes what is already there, and starts nothing.
- **After a restart** the times stay as they were. A look that was missed while
  the server was down happens once when it is back.
- **A look that fails** is logged and tried again after 5 minutes, then 10, 20
  and so on up to 4 hours, or at the next poll time if that is sooner. It goes on
  from the same place, so nothing is skipped.
- **Many new items** at once can take several looks, a minute apart.
- **A Gmail Trigger** starts for mail that arrives. Your drafts and the mail you
  send, the workflow's own answers included, do not start it. Mail you send to
  yourself does. To hear of sent mail too, put `in:sent` or `from:me` in Search,
  and for drafts `in:drafts`. A workflow that sends mail can then start itself.

Running the workflow by hand does not look: it starts with the input you give
it.

## MCP Server Trigger

**MCP Server Trigger** (`kilasflow.mcpTrigger`) publishes the tools attached to
it as an [MCP](https://modelcontextprotocol.io) server, so an MCP client such as
Claude Desktop, an IDE or another agent can list and call them. It takes tool
sub-nodes on its Tools input, the same ones an AI Agent takes except Human
Review, because a client waits for its answer. It has no output. With an
[AI Agent Tool](/guides/ai-agents/#let-one-agent-give-work-to-another) attached,
the client gives a whole agent a task and gets its answer.

Its endpoint is the trigger's webhook route, `/webhook/<route>`, and it is a
webhook in every way that protects the server: it exists only while the
workflow is active, the route is opaque and per tenant, and a request faces the
same rate limit, body limit, `webhook.require_auth` switch and authentication
as any other delivery. Authentication is None, Bearer auth (the
caller sends `Authorization: Bearer <token>`, checked against an
`httpBearerAuth` credential's `token`) or Header auth (an `httpHeaderAuth`
credential).

The endpoint speaks the **Streamable HTTP** transport (MCP revisions 2025-03-26
to 2025-11-25): each POST carries one JSON-RPC message and is answered with one
JSON object, or `202` with no body for a notification; a message without an
`id` is a notification whatever its method, so a `tools/call` sent without one
runs nothing. It is stateless and
issues no session id. A `GET`, which opens an event stream in both of the
protocol's HTTP transports, is answered `405` naming the transport: the legacy
HTTP+SSE transport that n8n's trigger served before its version 2 is not
supported, so point clients at the trigger's own URL.

What runs:

- `initialize`, `ping` and notifications are answered by the endpoint, with no
  execution.
- `tools/list` and `tools/call` each queue **one execution** of the workflow,
  started from the trigger. Its tools are built by the engine exactly as an AI
  Agent's are and called through the same executors, so the outbound policy,
  credential domain scopes and limits that hold for an agent hold here. The
  execution is on the record like any webhook run, which makes every call a
  client makes auditable; n8n records only calls, and listing here costs one
  short execution too.
- A tool that runs and fails is answered as a tool error (`isError: true`)
  that says only `The tool failed. Reference: <execution id>`. The tool's own
  failure is written for the workflow's owner, not for whoever holds the
  endpoint: an HTTP tool's names the host it called and repeats the upstream's
  error body, an outbound-policy refusal names the internal address it
  refused, and a credential, database or sub-workflow failure names what it
  could not reach. The full failure, with the caller's arguments, is kept in
  the execution's AI call log on the trigger's run, scrubbed of the run's
  resolved secrets like an agent's, so the owner looks it up by the reference.
  n8n's trigger hands the failure text to the client; this one does not.
- What a tool **answers** reaches the caller unchanged, so a tool that means to
  tell its caller something (a Code Tool returning `"No order matches
  A-17."`) says it in its answer rather than by failing.
- Arguments are checked against the input schema `tools/list` published before
  the tool runs. Arguments that do not fit are a tool error naming the
  mismatch in that schema's terms (`arguments.count: want number, got
  string`), never in the tool's own words. An unknown tool is JSON-RPC invalid
  params, and a malformed message is a parse or invalid-request error.
- A workflow that fails before answering, or does not answer within
  `webhook.response_timeout`, is an internal error with a generic message that
  names no node, followed by `(reference: <execution id>)`.
- A caller an authenticated endpoint refuses gets `401` with `Authentication
  failed.`, whether it sent no credential or a wrong one and whichever mode
  the trigger uses. A route that is not active answers `404` exactly as one
  that never existed.

The answer travels the way a Respond to Webhook node's does, so a split
api+worker deployment answers from the answer recorded on the trigger's run.

## Scheduling

A **Schedule** trigger holds one or more rules: every so many seconds, minutes,
hours, days, weeks or months, or a cron expression of five fields (six with
seconds first). Activating the workflow turns each rule into a schedule, and
deactivating it removes them. Your backend can also give a workflow a schedule
through [`/api/v1/schedules`](/reference/api/schedules/).

- **Time zone.** A rule is read in the workflow's `settings.timezone`, and in the
  server's
  [`execution.default_timezone`](/operate/configuration-reference/#executiondefault_timezone)
  when the workflow names none.
- **Resolution.** The server looks for due schedules every 15 seconds. A rule
  finer than that fires once a look.
- **After an outage** a schedule that came due while the server was down fires
  once, and then goes on at its usual times.
- **Several servers** on one database are safe: a due time is claimed in a
  transaction, so one of them starts the run.

The item says when: `timestamp` in the schedule's zone, `scheduledAt` in UTC, and
parts such as `Hour` and `Day of week`.

## Host events

A host event arrives from the embedding host itself rather than the public
internet: the host's backend calls `POST /api/v1/events` with its tenant key,
and every active workflow whose event trigger lists the event's type queues an
execution of its active revision. That is the recommended host → workflow path,
because one publish reaches every listening workflow, where a webhook route is
per workflow and a manual run call ignores activation entirely. See [the
embedding guide](/guides/embedding/) for the whole story.

Three kinds of trigger subscribe:

- The built-in **Host Event** trigger picks event types through its parameter,
  offered from the catalogues node packs declare.
- A trigger pack with no webhook is the same thing under the host's own name, with
  a picker of its own catalogue.
- A trigger pack with a webhook opts its events in with the `hostEvents` block, and
  a published event routes to the same port a webhook delivery with that event name
  would reach.

In every case the trigger item is the event document,
`{type, payload, occurredAt, eventId}`, so a workflow branches on
`{{ $json.type }}` and reads `{{ $json.payload }}`. Deduplication is per
`(eventId, workflow)`: within the delivery window a retried publish reaches each
workflow once, whatever idempotency key it carried.

A host-event trigger's [filter](#trigger-filters) is checked against the event
document before the workflow is queued. A workflow whose listening triggers all
refuse the event appears in the publish response's `filtered` list with
`reason: "filter"` and a `detail` saying why, and no execution is created. A
workflow with several listening triggers runs from the first one whose filter
admits the event. A filtered workflow is not claimed for the event id, so the
same event published again after the filter changes can still reach it. The
filter is stored with the subscription when the workflow is activated: change
it, then publish (or re-activate) the workflow for the new filter to apply.

## API operations

The inbound surface is `/webhook/{route}` and is **not** in the OpenAPI
document: it is registered as a plain handler for all methods, because its
behaviour is defined by the trigger node rather than by a route definition.
`POST /api/v1/workflows/{id}/activate` is what mints and binds routes;
`POST /api/v1/workflows/import` returns the routes it reserved for an imported
workflow's triggers. See the [HTTP API reference](/reference/api/).

## Source

`internal/webhook/webhook.go` (the handler, the uniform 404, the response
modes), `internal/webhook/sandbox.go` (the response sandbox), `internal/webhook/shape.go` (item shapes and HMAC verification),
`internal/webhook/lifecycle.go` (self-registration),
`internal/repository/webhooks.go` (`mintWebhookRoute`, binding resolution,
deduplication), `internal/api/routes.go` (where the prefix is reserved),
`internal/node/registry.go` (`WebhookDeclaration`).
