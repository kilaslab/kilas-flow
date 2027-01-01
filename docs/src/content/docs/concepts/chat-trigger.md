---
title: Chat Trigger
description: Start a workflow from a chat message, and open that chat to people on a page of its own or on your site.
sidebar:
  order: 10
---

**When chat message received** (`kilasflow.chatTrigger`) starts a workflow each time
somebody writes in a chat. To try one:

1. Connect the trigger to an **AI Agent** with a chat model.
2. Press **Open chat** below the canvas and send a message.
3. To let other people in, turn on **Make chat public**, save and activate the
   workflow. The address appears at the top of the trigger's properties.

Open the address and you have a chat page. To put the chat on your own site instead,
follow [Chat widget](/guides/chat-widget/).

![The settings of a public chat trigger: 1, Make chat public. 2, Copy URL beside its address](../../../assets/guides/node-when-chat-message-received-light.webp)

![The hosted chat page, with a question and the answer of the workflow](../../../assets/guides/chat-hosted-light.webp)

:::caution[A public chat is open to anyone]
Whoever has the address can write to it and use your model, until you choose a sign-in
under [Authentication](#authentication).
:::

## The address

```
https://<your instance>/webhook/<route>
```

It is a [webhook address](/concepts/webhooks/#the-address): random, and the same after
you switch the chat or the workflow off and on. It answers `404` while either is off.
`GET /api/v1/workflows/{id}/webhooks` lists it while the chat is public. The same
address with `/chat` after it works too.

## Hosted page or embedded widget

| Mode | What the address does |
| --- | --- |
| **Hosted chat page** (`hostedChat`, the default) | Opens a full-page chat in a browser, and takes messages. |
| **Embedded chat widget** (`webhook`) | Takes messages from a [widget on your site](/guides/chat-widget/#embed-the-widget-on-your-site). Opening it in a browser is a `404`. |

These settings change the hosted page only: **Opening messages** (one per line),
**Title**, **Subtitle**, **Input placeholder**, **Start with a welcome screen**,
**Welcome button text** and **Custom CSS**.

## Authentication

| Authentication | Who may chat |
| --- | --- |
| None (`none`) | Anyone with the address |
| Basic auth (`basicAuth`) | Whoever has the user name and password of the trigger's `httpBasicAuth` credential. The browser asks for them. |
| KilasFlow user auth (`kilasflowUserAuth`) | A person signed in to this workspace, or a visitor with an embed session |

A refused message is a `401`. On the hosted page, a visitor who is not signed in gets a
link to the sign-in page, which brings them back. A public chat with Basic auth cannot
be activated without its credential.

An [embed session](/guides/embed-sessions/) must be used from the origin it was made
for. It needs the `workflow:run` scope, for this workflow or a folder that holds it.
Send its token as `Authorization: Bearer …` or `X-KilasFlow-Embed`.

With [`webhook.require_auth`](/concepts/webhooks/#requiring-authentication-on-every-trigger)
on, the server refuses a chat set to None.

## Sending a message

The widget does this for you. Your own client sends one `POST` for each message:

```json
{
  "action": "sendMessage",
  "sessionId": "c1f0a6e2-5d1b-4b8e-9a51-6f3d2c7e8a90",
  "chatInput": "Do you ship to Bali?",
  "metadata": { "page": "/pricing" }
}
```

| Field | What it is |
| --- | --- |
| `action` | `sendMessage`, or [`loadPreviousSession`](#earlier-messages) |
| `sessionId` | The conversation, which a memory uses as its key. 1 to 128 letters, digits and `. _ : -`. |
| `chatInput` | The text, up to 16 KiB. It may be empty when files come with it. |
| `metadata` | Optional: a JSON object of up to 4 KiB. |

The run starts from those fields. Other fields are dropped. With KilasFlow user auth the
server adds the signed-in person as `user: {id, email}`, but not the holder of an embed
session.

:::caution[The session id opens the conversation]
Whoever knows a visitor's `sessionId` can continue that conversation, answer its open
question and load its earlier messages. The widget makes a random one. If you choose
your own, make it as hard to guess: never an email address or a customer number.

A sign-in does not change this for the memory. For private conversations among
signed-in members, use `{{ $json.user.id + ':' + $json.sessionId }}` as the memory's
session key, in the agent's memory and in the trigger's.
:::

### Files

Turn on **Allow file uploads** and send the same fields as `multipart/form-data`, with
up to ten `files` parts. The item gets a list, and the files are attached as `data0`,
`data1` and so on:

```json
"files": [
  { "fileName": "invoice.pdf", "fileSize": 48211, "mimeType": "application/pdf",
    "fileExtension": "pdf", "binaryKey": "data0" }
]
```

- **Allowed file types** is a list such as `image/*, application/pdf`. A file must match
  by its declared type and by its content, so a web page named `photo.png` is refused.
- The server needs [`binary.root`](/operate/configuration-reference/#binaryroot). If
  API and workers are [separate processes](/operate/deployment/#roles), both must share
  that storage.
- Files are deleted together with their run. Until then anyone who can read the run can
  download them, so set a short
  [`execution.retention`](/operate/configuration-reference/#executionretention).
- A run whose files are gone cannot be retried (`409`). Ask for the message again.

## Answering

**Response mode** decides how a message is answered.

| Response mode | The visitor gets |
| --- | --- |
| **When the workflow finishes** (`lastNode`, the default) | The first item of the last node that ran |
| **Streaming** (`streaming`) | The agent's text while it is written |
| **Using a Respond to Webhook node** (`responseNode`) | What that node returns, as for a [webhook](/concepts/webhooks/#four-ways-to-answer) |
| **Using Respond to Chat nodes** (`responseNodes`) | Each message a [Respond to Chat](#respond-to-chat) node sends |

**When the workflow finishes** answers `{"output": "…"}` for a workflow that ends with an
AI Agent. End other workflows with an Edit Fields node that sets `output`. The answer is
`{}` if the last node put out nothing. The **Chat** panel is less strict, so test the
public address too.

With **Streaming** the visitor reads the agent's text before a later step can check it.
Choose another mode if a step has to check or change the answer first.

In every mode a run that fails says only `Error in workflow`: with a `500`, or in a
stream as an `error`. If the visitor closes the page, the run goes on.

### The streaming format

A stream is newline-delimited JSON, one object on each line:

```
{"type":"begin","metadata":{"nodeId":"0","runIndex":0,"itemIndex":0,"timestamp":1766300000000}}
{"type":"item","content":"We ship to","metadata":{"nodeId":"0",…}}
{"type":"item","content":" Bali in three days.","metadata":{"nodeId":"0",…}}
{"type":"end","metadata":{"nodeId":"0",…}}
```

| Line | What to do |
| --- | --- |
| `begin`, `item`, `end` | Show the text of the `item` lines. Lines with one `nodeId` belong to one reply. |
| `error` | The run failed, ran too long or was stopped. `content` says which. |
| `reset` | Clear what you showed. The server restarted, and the answer starts over. |
| An empty line | Skip it. One comes every 15 seconds to keep the connection open. |

- Only the workflow's own **AI Agents** stream, with every turn: the visitor also sees
  what an agent writes before it calls a tool. An agent used as a tool, a classifier
  and a chain do not.
- If nothing streamed, the answer arrives as one `item`: the last node's `output`, else
  its `text`, else the whole item as JSON.

## Respond to Chat

**Respond to Chat** (`kilasflow.respondToChat`) sends a message into the chat at any
point of the workflow, such as "One moment…" before a slow step. Set the trigger's
**Response mode** to **Using Respond to Chat nodes**. In any other run the node fails and
says what is missing.

| Parameter | What it does |
| --- | --- |
| **Message** (`message`) | What the chat shows. An expression reads the first item. |
| **Operation** (`operation`) | **Send a message** (`send`, the default) passes the items on. **Send a message and wait for the reply** (`sendAndWait`) pauses the run until the visitor answers. |
| **Add the message to memory** (`options.memoryConnection`) | Adds a **Memory** input and stores the message there, so an agent with the same memory knows it was said. |
| **Limit wait time** (`options.limitWaitTime`) | [When to go on](#when-nobody-answers) without a reply. |

The node sends one message, however many items it gets. The messages arrive in the
[streaming format](#the-streaming-format), about a second after the node ran.

To have a visitor allow what an agent wants to do, use [Human
Review](/guides/ai-agents/#ask-a-person-before-a-tool-runs) with *Ask* set to **In the
chat**.

### Waiting for the visitor's reply

With `sendAndWait`, the visitor's next message **in the same session** continues the run.
The text is `$json.chatInput` in the node's output, added to the items the node got.

- **While a run is still answering**, another message in that session is refused with
  `409`. After the chat's [time limit](#limits) it starts a new run instead.
- **A session is remembered** for 25 hours after its last message, and as long as its
  question is open.
- **A reply is text.** A message with files is refused with `415` while the run waits.
- **With KilasFlow user auth**, only the same account can answer. With an embed session it is the
  same `actor`. Give each visitor a stable `actor` when you [create the
  session](/reference/api/embed/), or their next message after the token changes starts a
  new conversation.
- **Waiting is refused** in a retry of a chat run, in a workflow that another one calls,
  and in a run that only loads earlier messages.

### When nobody answers

Without a limit, the run fails after **24 hours** with `wait.expired`. With **Limit wait
time**, the run goes on at the limit with the items the node got. `$json.chatInput` is
then what it was before the question.

In JSON the limit is `options.limitWaitTime.values`. Gmail, Send Email and Telegram use
the same keys. Each can be an expression.

| Key | What it holds |
| --- | --- |
| `limitType` | `afterTimeInterval` (the default) or `atSpecifiedTime` |
| `resumeAmount`, `resumeUnit` | A number, 1 by default, of `seconds`, `minutes`, `hours` (the default) or `days` |
| `maxDateAndTime` | A time with its offset, `2027-01-01T09:00:00+07:00`. Without an offset it is UTC. |

The longest limit is seven days. The visitor does not see what the run says after the
limit, and their next message starts a new run.

### On the canvas

The **Chat** panel shows each message as it is sent, and your next message answers an open
question. **Reset session**, or leaving the editor, cancels a run that waits. A run
started with **Execute** has nobody to answer it, so send the message from the panel.

The conversation comes back when you reload the page in the same tab. The tab keeps only
ids, and the panel reads the messages from the chat's runs, so a message whose run is
deleted or not saved is missing. Somebody else who signs in on that tab starts an empty
chat. The embedded editor starts over after a reload.

The panel answers through `POST /api/v1/executions/{id}/chat-reply`. It works only for
runs the editor's chat started. A second reply, or one after the limit, is a `409`.

#### In the embedded editor

Your customers can answer a question in the embedded editor when the embed session has an
`actor`. Give each user an `actor.id` of their own, and use the same one in every later
token. **Users who share an id can answer each other's questions.**

- The session needs `workflow:run`, and answers only questions its own user started from
  the panel. Any other run is a `403`.
- You may replace the token with
  [`setSession`](/guides/embed-sessions/#lifetime-and-refresh) while the question is
  open. An expired token is a `401`.
- Without an `actor`, a node set to `sendAndWait` fails before it asks.

## Earlier messages

**Show earlier messages** decides what a returning visitor sees. A widget asks with
`{"action":"loadPreviousSession","sessionId":"…"}`.

| Setting | The answer |
| --- | --- |
| **Off** (`notSupported`, the default) | `{"data": []}` |
| **From memory** (`memory`) | The conversation in the memory you connect to the trigger's **Memory** input. Use the agent's own Simple Memory, Postgres Chat Memory or Redis Chat Memory. |
| **From a workflow run** (`manually`) | What the workflow returns. Branch on `$json.action` and return `{"data": [...]}`. |

The messages have LangChain's format:

```json
{"data": [
  {"lc": 1, "type": "constructor", "id": ["langchain_core", "messages", "HumanMessage"],
   "kwargs": {"content": "Do you ship to Bali?", "additional_kwargs": {}, "response_metadata": {}}},
  {"lc": 1, "type": "constructor", "id": ["langchain_core", "messages", "AIMessage"],
   "kwargs": {"content": "Yes, in three days.", "additional_kwargs": {}, "response_metadata": {}}}
]}
```

From memory they are the newest 200 messages, up to 512 KiB, oldest first. Tool calls and
system prompts are left out. A memory that cannot be read answers `500`, and the server
log says why.

## Limits

| Limit | Value | Past it |
| --- | --- | --- |
| Request body | [`webhook.max_body_bytes`](/operate/configuration-reference/#webhookmax_body_bytes), 1 MiB by default | `413` |
| One file | [`binary.max_bytes`](/operate/configuration-reference/#binarymax_bytes), and the body limit | `413` |
| Time for an answer | 10 minutes, or [`webhook.response_timeout`](/operate/configuration-reference/#webhookresponse_timeout) if that is longer | `504`, or an `error` in a stream. The run goes on. |
| Messages from one network | [`webhook.chat_caller_per_minute`](/operate/configuration-reference/#webhookchat_caller_per_minute), 30 a minute for each chat | `429` with `Retry-After` |
| Messages to the workspace | [`ratelimit.webhook_per_minute`](/operate/configuration-reference/#ratelimitwebhook_per_minute), and the queue | `429` with `Retry-After` |
| The workspace's [runs for the month](/operate/tenants/#runs-per-month) | The plan's | `429` without `Retry-After`. A conversation that waits for a reply goes on. |
| Conversations loading from memory | 4 at once in a workspace | `503` with `Retry-After` after 2 seconds |

| Status | What happened |
| --- | --- |
| `400` | The message breaks the format. The answer says what to fix. |
| `403` | The page's site is not in [Allowed origins](#browsers-cors-and-framing). |
| `415` | Files on a chat that does not take them, or a type that is not allowed. |
| `503` | The server is stopping, or cannot reach its database. Send it again. |

One network is one IPv4 address or one IPv6 `/64`. Refused messages count too, wrong
passwords included. `X-Forwarded-For` is not read, so behind a proxy all visitors share one
allowance. There, raise the setting, or turn it off with a negative number and limit
visitors at the proxy.

## Browsers: CORS and framing

**Allowed origins (CORS)** lists the sites whose pages may send messages. The default, `*`,
allows any. A message from another site is refused with `403` before anything runs.

- Separate the sites with commas, spaces or line breaks.
- Write each as the browser sends it: `https://shop.example`, without a default port or
  a path. Write an international domain in punycode, `https://xn--bcher-kva.example`.
- The hosted page itself is always allowed.
- **The list does not stop a server or `curl`**, which send no `Origin`. Use
  [Authentication](#authentication) for those.

The same list decides which sites may show the hosted page in an `<iframe>`. With
KilasFlow user auth, `*` allows none: name the sites.

:::caution[Set the public address]
Set `server.public_url` on a server the internet can reach. Without it, the server takes
any host name that points at it for its own, also one an attacker controls. You also need
it behind a proxy that changes `Host`, such as nginx without
`proxy_set_header Host $host`.
:::

## The hosted page's security model

The hosted page is not [sandboxed](/concepts/webhooks/#responses-render-sandboxed) like
other webhook answers, because it needs the visitor's sign-in. This policy holds it
instead, and no workflow can change it:

```
Content-Security-Policy: default-src 'none'; script-src 'nonce-<fresh>'; style-src 'unsafe-inline';
  connect-src 'self'; img-src 'self' data: blob:; font-src 'self' data:;
  base-uri 'none'; form-action 'none'; require-trusted-types-for 'script';
  frame-ancestors <allowed origins>
X-Content-Type-Options: nosniff
Referrer-Policy: same-origin
Cache-Control: no-store
```

The page runs one script, the server's own widget. Your title, messages and **Custom
CSS** reach it as text and styles, never as markup. Images and fonts from other sites do
not load, so put a picture for your CSS in a `data:` address.

## Moving from n8n

The settings and the message format have n8n's names and values, so a widget written for
n8n's chat works here. Four things differ:

- n8n's `n8nUserAuth` is `kilasflowUserAuth`. It lets in every member of the workspace,
  and visitors with an embed session.
- A chat gets a new address. Change it on every page that uses it.
- A Respond to Chat node waits for text only, not for an approval or a form.
- It waits 24 hours without a limit and seven days at most.

The [import report](/guides/n8n-migration/#3-read-the-report) names anything else that
changed in your chat.
