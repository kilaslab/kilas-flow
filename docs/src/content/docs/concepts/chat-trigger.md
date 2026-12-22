---
title: Chat Trigger
description: Open a workflow's chat to the world — a hosted chat page or an embedded widget — with authentication, streaming answers, Respond to Chat nodes, earlier messages and file uploads, on the same guarded webhook surface as every other trigger.
sidebar:
  order: 10
---

**When chat message received** (`kilasflow.chatTrigger`) starts a workflow from
a chat message. Out of the box it answers only the **Chat** panel on the
canvas, where the workflow's author tries it out. Switch on **Make chat
public** and the same workflow also answers people outside the
editor: on a chat page this instance hosts, or through a chat widget you place
on your own site.

The trigger's settings and the protocol the widget speaks use n8n's names and
values, so a chat moved from n8n and a widget written for n8n's chat keep
working. The page, the limits, the security model and every word on the page
are KilasFlow's own.

This page describes the trigger: its address, settings, protocol and limits.
Putting the chat in front of people (the hosted page's options, the widget
on your own site, its authentication and CORS from the browser's side) is the
[Chat widget and hosted chat](/guides/chat-widget/) guide.

## The address

A public chat is a webhook binding. Its address is the trigger's route:

```
https://<your instance>/webhook/<route>
```

The webhook address box at the top of the trigger's properties shows it once
the chat is public and the workflow saved, with a Copy button.
`GET /api/v1/workflows/{id}/webhooks` returns it, while the chat is public, as
`/webhook/<route>` without a host; the editor adds its own origin. n8n's
shape, the same address with `/chat` after it, reaches the same chat.
Everything [Triggers and webhooks](/concepts/webhooks/) says about routes holds:
the route is opaque and per trigger node, it exists only while the workflow is
active, and every miss is the same `404`. A chat that is not public has no
binding at all, so its address answers `404` exactly like one that never
existed. Turning **public** off and on again, or deactivating and activating
the workflow, keeps the same route, so a link you shared keeps working.

A chat that is public only goes live when the workflow is activated; the
canvas Chat panel works either way.

## Hosted page or embedded widget

**Mode** decides what a browser that opens the address gets.

- **Hosted chat page** (`hostedChat`, the default) serves a full-page chat at the
  address. Share the link and people chat with the workflow there.
- **Embedded chat widget** (`webhook`) serves no page: a `GET` or `HEAD` is
  `404`, before any authentication is asked for. The address
  only takes messages, from a chat widget on your own site. Point the widget at
  the address and list your site under **Allowed origins (CORS)**.

Both take messages by `POST` at the same address, and both are answered the
same way. The [chat widget guide](/guides/chat-widget/) shows how to embed the
widget and which of its options each setting below becomes.

The hosted page's own settings shape what visitors see: **Opening messages**
(one per line, shown before the visitor types), **Title**, **Subtitle**,
**Input placeholder**, **Start with a welcome screen** with its **Welcome
button text**, and **Custom CSS** (styles added to the page). They have no effect in
embedded mode, where your widget decides its own look.

## Authentication

| Authentication | Who may chat |
| --- | --- |
| None (`none`) | Anyone with the address. |
| Basic auth (`basicAuth`) | A caller with the user name and password of the trigger's `httpBasicAuth` credential. A browser prompts for them. |
| KilasFlow user auth (`kilasflowUserAuth`) | A person signed in to this instance in the chat's own workspace, or the holder of an embed session allowed to run the workflow. |

Basic auth is checked like any webhook's, in constant time against the stored
credential. Its challenge names the chat's own route as the realm, so a browser
that remembers the password of one chat does not offer it to another. A public
chat set to basic auth is refused at activation until its credential is
attached; a private chat asks no one to sign in, so basic auth left over from
when it was public needs none.

**KilasFlow user auth** admits exactly the callers the API would:

- **A signed-in person.** The dashboard's session cookie is revalidated the
  way the API revalidates it: a disabled account, a changed password or a
  session from another workspace is refused. The cookie is `SameSite=Lax`, so
  a request that names its origin must come from this instance itself, which
  is where the hosted page is; a sibling subdomain cannot ride on the session.
  The person reaches the workflow as `user: {id, email}` on the trigger item.
- **An embed session.** A request carrying an embed token (`X-KilasFlow-Embed`,
  or `Authorization: Bearer kfe1.…`) is that token's alone: it must be valid,
  used from the origin it was minted for, of this workspace, carry the
  `workflow:run` scope (a chat message is a run), and be minted for this
  workflow or for a workspace folder that holds it. A token that does not admit the request is a
  refusal, never a fall back to a cookie the same browser holds. The holder is
  your customer rather than an account here, so no `user` is put on the item.

A refused message is `401` with a problem body. A person who opens the hosted
page without being signed in gets a `401` page that links to the sign-in page,
which brings them back to the chat afterwards. A server that cannot check
sign-ins refuses every such chat (`500`) rather than answering everyone.

With [`webhook.require_auth`](/concepts/webhooks/#requiring-authentication-on-every-trigger)
on, Basic auth and KilasFlow user auth both count as authenticated, and a chat
set to None is refused like any unauthenticated trigger — its page included.

## Sending a message

A message is one `POST` to the address. As JSON:

```json
{
  "action": "sendMessage",
  "sessionId": "c1f0a6e2-5d1b-4b8e-9a51-6f3d2c7e8a90",
  "chatInput": "Do you ship to Bali?",
  "metadata": { "page": "/pricing" }
}
```

- `action` is `sendMessage`, or `loadPreviousSession` (below).
- `sessionId` names the conversation: 1 to 128 letters, digits and `. _ : -`.
  The widget makes one up per visitor; it is what a memory keys the
  conversation by.
- `chatInput` is the text, up to 16 KiB. It is required with `sendMessage`,
  and may be empty when files carry the message.
- `metadata` is optional: a JSON object of at most 4 KiB that travels into the
  run as it came.

When **Allow file uploads** is on, the same fields may come as
`multipart/form-data`, with up to ten `files` parts beside them. Without it a
multipart message is `415`.

The run starts from one item:

```json
{
  "action": "sendMessage",
  "sessionId": "c1f0a6e2-…",
  "chatInput": "Do you ship to Bali?",
  "metadata": { "page": "/pricing" },
  "files": [
    { "fileName": "invoice.pdf", "fileSize": 48211, "mimeType": "application/pdf",
      "fileExtension": "pdf", "binaryKey": "data0" }
  ],
  "user": { "id": "usr_…", "email": "ada@example.com" }
}
```

The item is built from the checked fields alone: any other key a caller sends
is dropped, and `user` is only ever the server's, so a caller cannot name
itself. Each file is stored under the run and attached as binary `data0`,
`data1`, … in the order sent, and `files` describes them. File uploads need
binary storage ([`binary.root`](/operate/configuration-reference/#binaryroot));
on a server without it, a message with files is refused with `415` before
anything runs, and one with a file larger than
[`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes) with
`413`.

Files reach the run only from the chat's own address: a run started any other
way (the run API, a sub-workflow call) whose input imitates them has them
dropped, not stored.

:::caution[Retention]
A message's files are written to binary storage before its run is queued, and
are kept nowhere else: the execution holds their names, types, sizes and ids,
never their contents. They are deleted with the execution, by hand or by
execution retention, so keep that retention short for chats that take files.
Anyone who can read the execution can download them until then. If the server
stops, or loses the database, just as a message is queued, the files of a run
that was never stored are deleted by a sweep about an hour later.

What a workflow does with a file's contents is its own: a node that decodes a
file into its items puts that text in the execution.
:::

A retry gets copies of the files, so deleting the original run takes nothing
from it. When the original's files are gone the retry is refused with `409`,
and the message has to be sent again.

In a split [API and worker deployment](/operate/deployment/#roles) the process
that takes the message stores its files and a worker reads them, so
`binary.root` must be storage they share. Without it the run fails and says
that the file is not in the worker's binary storage. Two installations with
different databases must not share it: see
[roles and sizing](/operate/deploy-for-saas/#roles-and-sizing).

Executions recorded by a build from before this change keep the base64 copy
their input was stored with until they are deleted or pruned. The executions
API no longer serves that copy, and a retry of such a run holds none. When you
upgrade a split deployment to this version, upgrade the workers first: an
older worker reads the files of a message taken by a newer server as empty.

**Allowed file types** is a comma-separated list of exact types and
`type/*` families (`image/*, application/pdf`); `*` takes anything. A file is
held to the list by the type its sender declared *and* by the type its bytes
show: a page renamed `photo.png` is refused as `text/html`. Bytes that say
little (plain text, XML, a zip container such as a Word document, unrecognised
binary) are left to the declared type. A file's name loses any directory part.

## Answering

**Response mode** decides how a message is answered.

**When the workflow finishes** (`lastNode`, the default) holds the request
until the run ends and answers with one item as JSON: the first item of the
last node that ran, as n8n's chat does. A workflow ending on an AI Agent
answers `{"output": "…"}`. When the last node that ran put out no item — a
Filter that kept nothing, say — the answer is `{}`, never an earlier node's
item; nodes after it that never ran (an untaken branch) do not count. This is
where a chat differs from a webhook answering from its last node, which passes
over a node that produced nothing.

The last node's word is final. Put a moderation or guardrails step after the
agent and the visitor sees what that step returns — a rewritten answer, an
empty one, or `{}` when it drops the item — never the agent's raw text. The
flip side: a workflow that ends on a write or an HTTP call answers with that
node's item, so end it on a node that says what the visitor should see (an
Edit Fields node setting `output` is enough). The canvas Chat panel is more forgiving while you build — it shows the
newest item that has an `output` or a `text` — so test the public answer with
the workflow active.

**Using a Respond to Webhook node** (`responseNode`) answers with whatever a
Respond to Webhook node in the workflow returns, exactly as for a webhook
trigger.

**Streaming** (`streaming`) answers while the run goes on, as
newline-delimited JSON, one chunk per line:

```
{"type":"begin","metadata":{"nodeId":"0","runIndex":0,"itemIndex":0,"timestamp":1766300000000}}
{"type":"item","content":"We ship to","metadata":{"nodeId":"0",…}}
{"type":"item","content":" Bali in three days.","metadata":{"nodeId":"0",…}}
{"type":"end","metadata":{"nodeId":"0",…}}
```

- Only the workflow's **AI Agents** stream. Other nodes that call a model — a
  text classifier, an information extractor, a basic chain, an output parser
  retrying a malformed answer — write text that is not a reply, so it stays
  inside the run. A workflow with no agent streams nothing until its reply.
  Each agent's text is opened by a `begin`, carried by `item` chunks, and
  closed by an `end` once the run is over.
- Every model turn of an agent streams, not just its final answer: text the
  model writes before it calls a tool reaches the visitor too.
- Streamed text reaches the visitor as the agent writes it, before any later
  node runs. A moderation or guardrails step after the agent cannot take back
  what already streamed; it can only add to it. When a later step must have
  the final word, use **When the workflow finishes** (`lastNode`) instead.
- `nodeId` is a positional label that groups one node's chunks: `"0"` for the
  first node the answer names, `"1"` for the next, and so on. It is stable
  within one answer and never the node's real ID.
- A run in which nothing streamed still answers in this shape: its reply (as
  chosen for `lastNode`) arrives as one `item` between a `begin` and an `end`,
  the item's `output`, else its `text`, else the item as JSON. When the last
  node that ran put out no item, no `item` (and no `begin`) is sent.
- A failed run ends what began and then sends
  `{"type":"error","content":"Error in workflow",…}`; a run that outlives the
  chat's time limit sends an `error` saying it did not finish in time, and a
  run the server's own shutdown stopped sends one saying so, as a held answer's
  `503` does. None names what failed inside the workflow.
- `{"type":"reset"}` means the run was recovered after a server restart and
  starts over: drop what was shown.
- A blank line is a keep-alive, sent every 15 seconds while the run goes on;
  skip it.

A visitor who closes the page leaves the run running; only the answer is
abandoned.

**Using Respond to Chat nodes** (`responseNodes`) lets the workflow say what
it wants, when it wants, with [Respond to Chat](#respond-to-chat) nodes, and
hold the conversation open for the visitor's answer. It is described in its
own section below.

A run that fails answers `500` with `{"message":"Error in workflow"}` in the
held modes. An answer, held or streamed, waits the longer of
[`webhook.response_timeout`](/operate/configuration-reference/#webhookresponse_timeout)
and ten minutes, since an agent's answer often takes longer than an API
call's; past that a held answer is `504`, a stream ends in an `error` chunk,
and the run keeps going either way.

## Respond to Chat

**Respond to Chat** (`kilasflow.respondToChat`) sends a message into the chat
that started the run. It works only in a workflow started by **When chat
message received** with **Response mode** set to **Using Respond to Chat
nodes** (`responseNodes`); in any other run it fails, saying which of the two
is missing. Put as many as the conversation needs, in any branch.

| Parameter | What it does |
| --- | --- |
| **Message** (`message`, required) | What the chat shows. An expression is read from the node's first item. |
| **Operation** (`operation`) | `send` (the default) says the message and passes the node's items on unchanged. `sendAndWait` says it and pauses the workflow until the visitor answers. |
| **Add the message to memory** (`options.memoryConnection`) | Gives the node a **Memory** input. The message is stored there as the AI's turn, so an agent using the same memory knows it was said. Left unwired, nothing is stored. A memory keyed from the input (the default, `{{ $json.sessionId }}`) reads the chat's session from the run's trigger item when the node's item carries none, as after an AI Agent, whose item is its answer. |
| **Limit wait time** (`options.limitWaitTime`) | For `sendAndWait`: how long to wait before going on without a reply, after an interval or at a time. See [When nobody answers](#when-nobody-answers). |

The node runs once for all its items, so three items still send one message.
n8n's first version spelled waiting as `waitUserReply: true`, and a workflow
that carries it waits too; importing from n8n writes it as the matching
`operation`, the setting the editor shows. Only a free-text reply is supported: a node set to
wait for an approval or a form (`responseType` other than `freeText`) is
refused when the workflow is saved.

### How the messages reach the chat

The answer is the [streaming](#answering) wire format, so a widget that
reads a streaming chat reads this one too. Each message is one `begin`, one
`item` holding the whole message, and one `end`, under a `nodeId` label of its
own, in the order the nodes sent them. A run that sent nothing ends with no
item, which a widget shows as an empty reply. A failed run ends with the same
`error` chunk as a streaming chat. The hosted page reads this format without
any setting.

Messages are read from the run's record, not from the node as it runs, so a
run on another worker answers the same. While the run works its messages are
read again about once a second (only the node runs that sent something, not
their data), so a message sent before a slow step ("One moment…") reaches the
visitor within a second or so, before the step ends; the rest arrive when the
run pauses or finishes. Each message is sent once. A workflow with a Respond
to Chat node saves its progress as it goes even when its settings turn
**Save execution progress** (`saveExecutionProgress`) off, because these
reads are of the saved node runs.
If the run outlasts the chat timeout (`webhook.chat_timeout`), the messages it
sent by then are streamed before the timeout's `error` chunk.

### Waiting for the visitor's reply

A Respond to Chat node set to `sendAndWait` pauses the run. The chat shows the
messages sent so far, ending with the waiting node's own, and the answer ends.
The visitor's next message **in the same session** resumes the run instead of
starting a new one: it becomes the waiting node's output, merged onto the
items the node was given, so the next node reads the answer as
`$json.chatInput` (with the message's `metadata`, if any). The run's later
messages then stream back as the answer to that message.

- The chat remembers, per chat and per `sessionId`, the run that session's
  last message started or resumed. Only that session's next message can resume
  it; the wait has no resume link, and the [resume URL](/concepts/execution-model/#suspending-to-storage-and-resuming)
  answers `404` for it, so nobody can put words in the visitor's mouth. In a
  chat that requires a KilasFlow sign-in, the session also belongs to the
  signed-in account: another account sending the same `sessionId` starts a
  conversation of its own, and the reply's `user` is whoever sent it. For the
  holder of an embed session the session belongs to the host's user the
  token was minted for (its `actor`, or the embed session itself when the host
  named none), so two of your customers who pick the same `sessionId` never
  answer each other's run; they are still never named as the item's `user`.
  A token minted with no `actor` keys the conversation on its own embed
  session, which lasts 15 minutes by default
  ([`embed.session_ttl`](/operate/configuration-reference/#embedsession_ttl),
  30 at most). A host that mints a fresh token when the old one runs out
  starts another embed session, and the visitor's next message no longer
  finds the run waiting for them: it starts a new conversation. To keep a
  Respond to Chat conversation across token rotation, set `actor` to your own
  stable, opaque id for the visitor when you
  [create the embed session](/reference/api/embed/); the conversation then
  follows the visitor from one token to the next.
- **The `sessionId` is the only key to the conversation.** Whoever sends a
  message with it answers the run waiting there. The widget makes a random one
  for each conversation; if you choose your own (an embed that passes
  `sessionId` in its metadata, a host app), make it just as hard to guess:
  never an email address, a customer number or anything another visitor could
  know.
- A message while the session's run is still answering the previous one
  (queued, running, or waiting on a Wait node or a form) and less than the
  chat timeout (`webhook.chat_timeout`) after that message is refused with
  `409` (`The previous message is still being answered`): it does not start a
  second run beside the first. Send it again once the answer arrives. Two
  messages racing for one wait resume it once, and the loser gets the same
  `409`. The timeout counts from the previous message, which is as long as
  its answer is streamed: once the chat has answered it with the timeout's
  `error` chunk, the next message starts a new run, and the earlier run is
  left to finish on its own (a run waiting on a Wait node or a form included).
- The session itself is remembered for 25 hours from its last message, and
  at least an hour past the end of a question its run waits on, whether or not
  the visitor was still connected when the run asked it.
- A run that finished or failed is not resumed either, nor is a run waiting
  on something else (a Wait node, a form) once the chat timeout after the
  previous message has passed: the message starts a new run, which the
  session then remembers.
- A reply is admitted like a new message: refused with `503` while the server
  stops, and with `429` when the workspace's queue is full, before the wait is
  touched. If the session's last run cannot be read (the database is
  unreachable), the message is refused with `503` rather than starting a run
  beside one that may be waiting.
- A message with files is refused with `415` while the session's run waits:
  the reply becomes a node's output, and only the trigger stores a message's
  files. Send the reply as text.
- Waiting is refused in a run no message of the session can reach: a retry of
  a chat run (retry it by sending the message again), and a run that a session
  loaded by hand started (`loadPreviousSession`). The node fails, saying so,
  before it says anything.
- Respond to Chat answers only in the workflow the chat starts. A
  sub-workflow called from it starts from its own trigger, so a Respond to
  Chat node there fails, and waiting is refused in any called sub-workflow,
  as every wait is.

### When nobody answers

Without a limit a wait lasts **24 hours**. Unanswered by then, the run fails
with `wait.expired`, as any wait that expires does, and the session's next
message starts a new run.

**Limit wait time** gives the workflow the last word instead. It is n8n's
setting under n8n's keys, `options.limitWaitTime.values`, as the Gmail and
Telegram nodes take it:

| Key | What it holds |
| --- | --- |
| `limitType` | `afterTimeInterval` (the default) or `atSpecifiedTime`. |
| `resumeAmount`, `resumeUnit` | The interval: a number (1 when left out) of `seconds`, `minutes`, `hours` (the default) or `days`. |
| `maxDateAndTime` | The time. Write its offset (`2027-01-01T09:00:00+07:00`); without one it is read as UTC. |

Each can be an expression. When the limit passes with no reply:

- The run goes on by itself. The node passes on the items it was given, so the
  next node sees what it would have seen had the node only sent its message: a
  reply arrives in `$json.chatInput`, and after a timeout that field is what it
  was before the question.
- The question is over. The session's next message starts a new run, at once,
  even while the old one is still at work. A reply sent in the same moment as
  the limit is taken once or not at all: one of the two continues the run.
- What the run says after the limit is kept in the execution, but no visitor is
  shown it: an answer is streamed only to the message that asked for it, and
  that answer ended with the question. If the run stops at another Respond to
  Chat node that waits, the session's next message answers that one.

The deadline is stored with the run, so it holds across a restart and on any
worker; one that passes while the server is down is settled when it is back. A
limit can be 7 days away at most. A longer interval is refused when the workflow
is validated; a longer one from an expression, a time more than 7 days away and a
time already past fail the node when it runs, before it says anything.

### On the canvas

The canvas **Chat** panel answers the way the public chat does. With the
response mode set to **Using Respond to Chat nodes**, each message a Respond to
Chat node sends is its own reply in the panel, in the order the nodes ran,
shown as each one is sent; the last node's output is not shown. A run that
fails after a message keeps what it said, then the error. A run that sends
nothing says so in the panel, where the public chat would answer with an empty
reply.

A node set to `sendAndWait` asks its question in the panel, and the run waits.
The input then says that the next message answers it: sending it resumes the
same run, with the reply as the node's output (`chatInput` holds the text, as
on the public chat), and the panel goes on showing what the run says next. The
reply goes to `POST /api/v1/executions/{id}/chat-reply`, which answers only a
run the editor's chat started (a manual run a signed-in member queued, with the
message's `sessionId` as its trigger item; on an install with sign-in turned
off, the dashboard's own run), in the same session, while it waits on the
chat; a second reply to the same question is refused with `409`, and so is one
after the wait's limit. When the limit passes the panel stops asking for an
answer, and the next message starts a new run. **Reset
session** cancels a run still waiting for an answer, and so does leaving the
editor: the panel's conversation is not kept, so nothing could answer it later.
A run started with **Execute** whose sample input is a chat message stops at
the question with nobody to answer it, so the editor cancels it and says to
send the message from the Chat panel instead. Waiting is still refused,
before anything is said, in a manual run an API key queued, in a retry and in a
called sub-workflow. A reply from the panel carries text only.

#### In the embedded editor

The embedded editor's Chat panel asks and answers the same way, once the host
names its user: [create the embed session](/reference/api/embed/) with an
`actor`, and give every later token for that user the same `actor.id`. All the
users of one embedded workflow can read its runs, so the actor is what tells
whose question it is:

- An embed session answers only a run of its own workflow that a session with
  the same `actor.id` started from the Chat panel, in the same chat session,
  while it waits on the chat. It needs `workflow:run`. Another user's run is
  refused with `403`, and so is every run for a session with no actor.
- The token may change while the run waits. A host that replaces an expiring
  one with [`setSession`](/guides/embed-sessions/#lifetime-and-refresh) keeps
  the question open; an expired token answers nothing (`401`).
- The reply is held to what the token it comes with may reference, as a run
  is. A new token that no longer grants a credential the run uses is refused.
- In a run started by a session with no actor, a node set to `sendAndWait`
  fails before it asks and says that the session names no actor.
- An approval, a form and a webhook wait are never answered from an embed
  session, nor is a question in a run a member, an API key or the public chat
  started.

`actor.id` is what your backend says it is. Give each user their own: users who
share one can answer each other's questions.

## Earlier messages

A returning visitor's widget sends `{"action":"loadPreviousSession",
"sessionId":"…"}` to show the conversation so far. **Show earlier messages**
decides what it gets:

- **Off** (`notSupported`, the default) answers `{"data": []}`. No run starts.
- **From memory** (`memory`) gives the trigger a **Memory** input. Wire the
  memory the workflow's agent uses — Simple Memory, Postgres Chat Memory or
  Redis Chat Memory — into it, and the conversation is read from that memory
  directly, with no run: the same store, under the same session key (an
  expression over the trigger item resolves as it does in the run), with the
  chat's own workspace's credentials. The input is required while this option
  is on, so a chat cannot be activated without it.
- **From a workflow run** (`manually`) runs the workflow with the load as its trigger
  item (`action` is `loadPreviousSession`, and there is no `chatInput`), and
  answers with what the run answers, as in **When the workflow finishes** or
  **Using a Respond to Webhook node**. Never streamed: what the widget waits
  for is the list. The workflow branches on `$json.action` and returns
  `{"data": [...]}` itself.

From memory, the answer is the conversation as LangChain serialises messages,
which is what n8n answers and what n8n's widget reads:

```json
{"data": [
  {"lc": 1, "type": "constructor", "id": ["langchain_core", "messages", "HumanMessage"],
   "kwargs": {"content": "Do you ship to Bali?", "additional_kwargs": {}, "response_metadata": {}}},
  {"lc": 1, "type": "constructor", "id": ["langchain_core", "messages", "AIMessage"],
   "kwargs": {"content": "Yes, in three days.", "additional_kwargs": {}, "response_metadata": {}}}
]}
```

Only what was said is shown: the visitor's messages and the agent's answers.
Tool calls, tool results, system prompts and an answer turn with no text are
how the agent got there, and are left out. At most the newest 200 messages and
512 KiB are returned, oldest first. The memory's own age bound still applies,
so a conversation it has let lapse is not brought back. A memory that cannot be
read answers `500` with a generic message; the cause goes to the server log.

:::caution[The session id is the only key to a conversation]
Anyone holding a visitor's `sessionId` can load that visitor's conversation
from a chat that loads from memory, and continue it, the same way the visitor
can. The widget makes the id random, but nothing else ties it to the visitor.
**KilasFlow user auth does not change this on its own:** it decides who may use
the chat, not whose conversation a session id opens, so any signed-in member of
the workspace who learns another member's session id can load that
conversation. For a chat whose conversations are private, make the memory's
session key include the signed-in user, for example
`{{ $json.user.id + ':' + $json.sessionId }}`, in the memory the agent uses and
the one wired into the trigger (the same node, normally). `user` is set by the
server from the sign-in, so a caller cannot name someone else. An embed
session's holder has no `user`, so such a key suits a chat used by signed-in
members; give embedded customers a session key your own host makes for them.
:::

Reads from memory are bounded per workspace: at most four conversations load at
once across all of a workspace's chats, since each read is a connection to a
store that may be your own database or Redis. A load that finds no free slot
within two seconds is refused with `503` and `Retry-After`; the widget can
simply try again. A visitor's read never changes the store: a Postgres Chat
Memory table that does not exist yet reads as an empty conversation (it is not
created until the agent first writes), and a Redis key that holds something
other than a conversation reads as empty too, exactly like a key that does not
exist, so a session id cannot be used to probe the store.

## Limits

| Bound | Value |
| --- | --- |
| Request body | [`webhook.max_body_bytes`](/operate/configuration-reference/), 1 MiB by default; `413` past it |
| `sessionId` | 1 to 128 of `A-Z a-z 0-9 . _ : -` |
| `chatInput` | 16 KiB |
| `metadata` | a JSON object of 4 KiB, nested less than 1,000 deep |
| Files | 10 per message, each within the body limit and binary storage's own |
| Earlier messages returned | the newest 200, within 512 KiB |
| Held or streamed answer | the longer of `webhook.response_timeout` and 10 minutes; `504` (or an `error` chunk) past it |
| Messages per caller | [`webhook.chat_caller_per_minute`](/operate/configuration-reference/#webhookchat_caller_per_minute), 30 a minute per chat from one network (an IPv4 address, or an IPv6 `/64`) by default, `sendMessage` and `loadPreviousSession` alike; `429` with `Retry-After` past it |
| Messages | the workspace's webhook rate limit ([`ratelimit.webhook_per_minute`](/operate/configuration-reference/#ratelimitwebhook_per_minute)) and queue bound, `429` past either |
| Loads from memory at once | 4 per workspace, waiting up to 2 seconds for a slot; `503` with `Retry-After` past it |

A message that breaks the protocol is `400` with a problem body that says what
to fix, and nothing runs. A message the queue or a rate limit turns away is
`429` with `Retry-After`, and nothing is queued; loading from memory, which
starts no run, still counts against both rate limits. The per-caller limit is
what keeps one anonymous client from spending the whole workspace's allowance
and locking every other visitor out: it is checked first, so a message it
refuses spends none of the workspace's allowance. Opening the hosted page
spends none of the per-caller limit, though the page is still a request to the
workspace's webhook rate limit. Every request is counted in
[`kilasflow_webhook_requests_total`](/operate/metrics/).

A caller is the connection's own address; `X-Forwarded-For` is not trusted, as
for a trigger's IP allow-list and an endpoint's
[per-caller rate limit](/concepts/api-endpoints/#rate-limit-per-caller). Behind a reverse
proxy every visitor arrives from the proxy's address and so shares one
allowance, and an office behind one NAT shares one too. There, raise
`webhook.chat_caller_per_minute`, or set it to a negative number to turn it
off, and rate-limit per visitor at the proxy instead. `0` means the default.

The allowance is checked before a message is authenticated, so refused
messages count too: wrong Basic Auth credentials, or a caller that
KilasFlow user auth turns away, spend the network's allowance like any
other message. That caps password guessing, and it also means one
misbehaving client can hold back the other visitors on its network for the
rest of the minute.

## Browsers: CORS and framing

**Allowed origins (CORS)** lists the sites whose pages may send messages to
the chat at all: `*` (the default) allows any origin, and a list allows only
its own. For a chat this is more than the CORS answer other webhooks give. A
message (`sendMessage` or `loadPreviousSession`, JSON or multipart) whose
`Origin` the list does not name is refused with `403` and a problem body
before it is counted against any rate limit, reads any history or runs
anything. Withholding the CORS header alone would not do: a message with
files is a form post, which a browser sends without asking first, so any site
could otherwise run the workflow from its visitors' browsers. `Origin: null`
(a sandboxed frame, a local file) is refused unless the list is `*`.

Two callers are never held to the list:

- **This instance's own pages.** The hosted page posts from the instance's own
  origin, so it may always send messages, whatever the list names. That origin
  is `server.public_url`'s when it is set, and otherwise the request's: https
  on a TLS connection, else the first entry of a proxy's `X-Forwarded-Proto`,
  with the request's `Host`. It is the same origin KilasFlow user auth and
  the embedded editor hold a request to.
- **Callers that send no `Origin`.** A server-to-server call, `curl` or a
  backend sends none and can claim any it likes, so the list is no gate for
  it. Use [Authentication](#authentication) to decide who may call the chat
  from a server.

Set `server.public_url` on an instance the internet can reach. Without it,
the instance takes any name a request arrives under as its own, including a
name someone else controls that they point at your instance's address (DNS
rebinding); with it, only that address's origin is. A proxy that rewrites
`Host` — nginx without `proxy_set_header Host $host`, or Vite's dev proxy
with `changeOrigin` — also needs it, or the hosted page of a chat with a list
is refused.

A browser's preflight `OPTIONS` is answered without running anything, and
advertises `GET`, `POST` and `OPTIONS`.

Entries are separated by commas, spaces or line breaks; case and a trailing
slash do not matter (`https://Shop.example/` matches a page at
`https://shop.example`). Write each entry as a browser sends it: without a
default port (`https://shop.example`, not `https://shop.example:443`), and an
internationalized domain name in punycode (`https://xn--bcher-kva.example`,
not `https://bücher.example`).

The same list decides who may frame the hosted page: `*` lets any site put it in
an `<iframe>`, and a list of origins lets only those sites (and this instance)
do so. A chat with **KilasFlow user auth** is never framed by any site: with `*`
or no list it can be framed by this instance alone, and with a list by this
instance and the origins it names, because a framed page acts with the
visitor's session. An entry that is not exactly an origin, such as one with a
path, is left out rather than guessed at.

## The hosted page's security model

Every other answer under `/webhook/` is
[sandboxed](/concepts/webhooks/#responses-render-sandboxed), because a workflow
writes it. The chat page is KilasFlow's own document, so it keeps its origin —
which is what lets a signed-in person's session reach the chat — and is held to
a policy that leaves nothing on it for the workflow to run:

```
Content-Security-Policy: default-src 'none'; script-src 'nonce-<fresh>'; style-src 'unsafe-inline';
  connect-src 'self'; img-src 'self' data: blob:; font-src 'self' data:;
  base-uri 'none'; form-action 'none'; require-trusted-types-for 'script';
  frame-ancestors <allowed origins>
X-Content-Type-Options: nosniff
Referrer-Policy: same-origin
Cache-Control: no-store
```

- The one script is this instance's chat widget, at `/chat-widget/v1/hosted.js`,
  admitted by a nonce drawn fresh for every response. No other script runs,
  inline or loaded.
- What the chat's author wrote — the title, subtitle, initial messages,
  placeholder, button text and custom CSS — reaches the page as JSON data in a
  script element the browser never executes, encoded so it cannot close that
  element, and the title as escaped text. The widget renders it as text and
  styles, never as markup.
- Custom CSS can restyle the page and nothing more: styles are the one thing
  the policy admits inline, while scripts, frames, forms, plugins and the base
  URL stay shut, and the page connects to this instance alone. When
  `server.public_url` names another origin than the one the page was opened
  at, that origin is allowed to be connected to as well.
- Images load from this instance or inline `data:` and `blob:` URLs only, so
  custom CSS cannot point an image at another host to learn who opened the
  page.
- `require-trusted-types-for 'script'` keeps the DOM's markup and script sinks
  closed to plain strings, so text the widget renders cannot become markup.
- The page is never cached, because its nonce is per response.
- A link in a reply tells the site it opens nothing about the page
  (`same-origin`). The page's own messages name their origin whatever the
  policy, since the widget sends them as CORS-mode requests, and that is how
  the chat tells them from another site's (see
  [Browsers: CORS and framing](#browsers-cors-and-framing)); `same-origin`
  rather than `no-referrer` also keeps a no-cors request or a form post from
  the page naming its origin instead of `null`.

The policy is set by the server for this page alone, after the workflow could
have set anything, so no workflow can loosen it or give it to another answer.

## Moving from n8n

The trigger's parameters keep n8n's keys and values (`public`, `mode`,
`authentication`, `initialMessages`, and the `options` collection), and the
wire format is n8n's: the request fields, the item, the streaming chunks and
the LangChain history. One difference is deliberate:

- n8n's `n8nUserAuth` is `kilasflowUserAuth` here, and it also admits embed
  sessions, which is how a SaaS lets its own customers into a chat.

Respond to Chat keeps n8n's keys too (`message`, `operation`,
`options.memoryConnection`, `options.limitWaitTime`, and the first version's
`waitUserReply`). Three
things differ: a node can wait only for a free-text reply, not an approval or
a form; a wait lasts 7 days at most, and 24 hours without a limit
(`options.limitWaitTime`), where n8n's never ends; and its messages reach the chat from the run's record, read about once a
second while the run works, rather than as each node runs.

Importing an n8n workflow carries the chat as it was: public or private,
hosted or embedded, its authentication, opening messages and options, from
every version n8n publishes (1 to 1.5). A setting the export left out because it
held n8n's default arrives as the value the chat ran with. The import report
names what changes:

- `n8nUserAuth` arrives as `kilasflowUserAuth`. n8n's
  `requireExecuteAccess` and `trustedSource` are not carried, so any signed-in
  member of the workspace can chat. The item carries `user` as `{id, email}`
  for signed-in members, whatever `includeUserInOutput` said, and without
  n8n's `firstName` and `lastName`; an embed session's message carries no
  `user`.
- A private chat's authentication is not carried: n8n never asks a private
  chat's visitors to sign in. An `httpBasicAuth` credential is left behind
  wherever n8n did not use it: on a private chat, and on a public chat whose
  authentication is `none` or `n8nUserAuth`. It stays for an `authentication`
  that is an expression, which may pick basic auth.
- The memory wired into a public chat that shows earlier messages from memory
  stays wired, and so does one wired into a chat whose `options` are one
  expression. A private chat has no Memory input in n8n, so a memory wired to
  one, and its `loadPreviousSession: memory`, are not carried.
- `responseNodes` is kept, and its Respond to Chat nodes import as
  `kilasflow.respondToChat` with their message, operation (version 1's
  `waitUserReply`, which n8n leaves out when it waits, becomes the matching
  operation), memory option and edge, and wait limit. The report names a limit
  longer than 7 days, which is set to 7, and a wait with no limit, since a wait
  here then ends after 24 hours; a reply that is an approval or a
  form, a missing message and options given as one expression, which block;
  the visitor's reply, which n8n also added to the memory and this server does
  not; and, where a step reads the node's output, that of versions 1.1 (reply
  under `data`) and 1.3 (passes on the chat's message), which here is 1.2's.
- An expression in a chat setting, or in place of the whole `options`, is kept
  and flagged, since the chat refuses one; so is a value the chat does not
  accept, such as a `public` that is not true or false. The editor shows
  `options` that are one expression as unreadable, with a Clear button: clear
  them and add each option again.
- A text setting that n8n marked as an expression but that has no `{{` in it,
  such as an opening message written `=Hi there!`, is not an expression: n8n's
  editor adds the `=` to any field switched to Expression and shows the text
  after it, so that text is what arrives. Allowed origins are the exception,
  since n8n reads them without evaluating them, and so is a text that starts
  `==`; both stay expressions.
- n8n Chat Hub's settings and `options.autoSaveHighlightedData` are not
  carried, and files are named `data0`, `data1`, … whatever
  `options.binaryPropertyName` said.
- Texts left at n8n's defaults show KilasFlow's own wording, and a hosted page
  left at n8n's greeting opens with KilasFlow's default one.

The chat's address is minted here on activation, so every page that embeds the
chat and every link shared to it needs the new address. Exporting writes the
chat back under n8n's keys, `kilasflowUserAuth` as `n8nUserAuth` with
`includeUserInOutput` on; a private chat is written without the authentication,
hosted-page options, allowed origins, earlier messages, Respond to Webhook
answer and wired memory n8n's private chat does not have. A Respond to Chat node is
written at the version it came from, or at 1.2 when written here or imported from
version 1. The full list is in
[Migrating from n8n](/guides/n8n-migration/#triggers).
