---
title: Chat widget
description: Put a workflow’s chat on a page KilasFlow hosts, or in a widget on your own site.
---

A workflow that starts with a **Chat Trigger** answers chat messages. There are
two ways to put that chat in front of people, and both run the same widget:

- **The hosted chat page**: a full-screen chat that KilasFlow serves. You send
  people the link.
- **The embedded widget**: a chat button or panel on your own site.

There is nothing to install. Your page loads the widget's JavaScript from
`/chat-widget/v1/` on the KilasFlow instance that runs the workflow, so the
widget always matches that instance's trigger. The source is the
`@kilaslab/flow-chat` package in `sdk-chat/` of the repository; it is not
published to npm.

The settings of the trigger, its protocol and limits, and the hosted page's
security model are on the [Chat Trigger](/concepts/chat-trigger/) page.

## Give the chat an address

A Chat Trigger answers only the canvas **Chat** panel until you open it up:

1. In the trigger's properties, switch on **Make chat public**.
2. Choose the **Mode**: **Hosted chat page** for a page this instance serves,
   or **Embedded chat widget** for a widget on your own site.
3. Save and activate the workflow.

The chat's address then appears at the top of the trigger's properties, in
the webhook address box, with a Copy button: `https://<instance>/webhook/<route>`,
where the route is an opaque value minted for the trigger.
`GET /api/v1/workflows/{id}/webhooks` lists it, while the chat is public, as
`/webhook/<route>` without a host: the editor puts its own origin in front,
and so should anything that reads it from the API. The address answers only
while the workflow is active and the chat is public; otherwise it is a `404`
like any unknown address. Switching the chat or the workflow off and on again
keeps the same route, so a link you shared keeps working.

## The hosted chat page

The hosted page is the quickest way to share a chat: with **Mode** set to
**Hosted chat page**, the chat's address is a link that opens a full-screen
conversation. The server writes the trigger's settings into the page as JSON,
and `/chat-widget/v1/hosted.js` reads them and mounts the chat. Each setting
in the trigger's properties becomes one widget option:

| In the trigger's properties | Widget option | On the page |
| --- | --- | --- |
| **Opening messages** | `initialMessages` | Replies shown before anyone writes, one per line. |
| Options › **Title**, **Subtitle**, **Input placeholder** | `i18n.title`, `i18n.subtitle`, `i18n.inputPlaceholder` | The heading, the line under it and the hint in the message box. The title is also the page's `<title>`. |
| Options › **Start with a welcome screen**, **Welcome button text** | `showWelcomeScreen`, `i18n.getStarted` | A start screen with one button before the conversation. |
| Options › **Response mode**: **Streaming** or **Using Respond to Chat nodes** | `streaming` | The reply appears as the agent writes it, or each message as the workflow sends it. |
| Options › **Show earlier messages**: **From memory** or **From a workflow run** | `loadPreviousSession` | A returning visitor sees the conversation so far. |
| Options › **Allow file uploads**, **Allowed file types** | `allowFileUploads`, `allowedFilesMimeTypes` | An attach button and the types it offers, shown only on a server with binary storage, where files can be kept. |
| Options › **Custom CSS** | `customCss` | Styles added to the page. |

The page's theme follows the visitor's system (`theme: 'auto'`), and its own
words their browser's language: English or Indonesian. What you wrote in the
options above stays as you wrote it. Settings that
cannot be read, or a page without a usable webhook URL, show a visible "This
chat is unavailable" notice rather than an empty page.

The page and the trigger share an origin, so the chat sends the browser's
credentials for that origin with every message (`credentials:
'same-origin'`): a chat protected by basic auth or by a KilasFlow sign-in
works on its hosted page without any token. See
[Authentication](#authentication).

The page is served with a strict Content-Security-Policy: scripts only by a
nonce drawn for each response, styles only inline, requests only to its own
origin, no images or fonts from elsewhere, and the DOM's markup and script
sinks closed to plain strings (Trusted Types). The widget needs nothing more. The
[Chat Trigger page](/concepts/chat-trigger/#the-hosted-pages-security-model)
lists the policy in full.

## Embed the widget on your site

Set the trigger's **Mode** to **Embedded chat widget**. Its address then
serves no page (a `GET` is `404`) and only takes messages, which is what a
widget on another site sends. List your site's origin under the trigger's
**Allowed origins (CORS)** (see [below](#cors-and-allowed-origins)), and use
the chat's address as the widget's `webhookUrl`.

Load the custom element from your instance and place it where the chat
belongs. In the default `window` mode it is a round button in the bottom-right
corner that opens a floating panel; below 480 px of screen width the open
panel fills the screen.

```html
<script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>

<kilasflow-chat
  webhook-url="https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f"
  title="Support"
  subtitle="We usually answer within a minute."
  show-welcome-screen
></kilasflow-chat>
```

`mode="fullscreen"` instead fills the element's parent, for a chat that is
the whole page or a whole panel of it. It takes the parent's height, so the
parent needs one (`height: 100vh`, or a flex or grid item that is stretched):
inside a parent whose height comes from its content, the chat has nothing to
fill and collapses.

The `window` mode's button and panel are `position: fixed` to the viewport.
An ancestor with a `transform`, `filter`, `perspective` or `contain: paint`
(or `layout`) becomes their containing block instead, so inside one they are
placed against that ancestor and clipped by it. Put the element outside such
containers, directly under `<body>` if in doubt.

To control it from script, mount it with `createChat`, which returns the
chat's controls:

```js
import { createChat } from 'https://kf.example.com/chat-widget/v1/index.js';

const chat = createChat({
	webhookUrl: 'https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f',
	initialMessages: ['Hi! Ask us anything about your order.'],
	i18n: { title: 'Support', inputPlaceholder: 'Write a message…' },
	metadata: { plan: 'pro' }
});

document.querySelector('#contact')?.addEventListener('click', () => chat.open());
```

The handle has `open()`, `close()`, `toggle()`, `newSession()`,
`send(text)` and `destroy()`. `send(text)` sends as if the visitor had typed
it and resolves when the reply has finished; it is ignored (and resolves at
once) while a reply is still in progress, so wait for the previous call
before sending the next. The element exposes the same handle as
`element.chat`, and takes the options its attributes do not cover through
its `options` property. Assigning `options` remounts the chat, ending a reply
in progress, only when a value changed: objects and arrays are compared by
content, and `onEvent` and `authToken` are always read from the latest
assignment, so a framework that passes a fresh but equal object on every
render costs nothing. To apply a change made to the options object in place,
assign that same object again: that always remounts.

### Options

| Option | Attribute | Default | |
| --- | --- | --- | --- |
| `webhookUrl` | `webhook-url` | required | The trigger's URL, absolute or root-relative. |
| `mode` | `mode` | `window` | `window` or `fullscreen`. |
| `i18n.title`, `i18n.subtitle`, `i18n.inputPlaceholder` | `title`, `subtitle`, `placeholder` | English | Every other visible or announced string is in `i18n` too. Pass `indonesianI18n` for Indonesian. |
| `showWelcomeScreen` | `show-welcome-screen` | off | A start screen with a button before the conversation. |
| `loadPreviousSession` | `load-previous-session` | off | Show a returning visitor's earlier messages: turn it on when the trigger's **Show earlier messages** is not **Off**. |
| `streaming` | `streaming` | off | Show the reply as the workflow streams it: turn it on when the trigger's **Response mode** is **Streaming** or **Using Respond to Chat nodes**. |
| `theme` | `theme` | `auto` | `light`, `dark`, or `auto` to follow the visitor's system. |
| `initialMessages` | | none | Replies shown at the start; never sent. |
| `allowFileUploads`, `allowedFilesMimeTypes`, `maxFileSizeBytes` | | off, any, none | Attach button, accepted types (`image/*, .pdf`) and size limit. |
| `metadata` | | none | Sent with every message as `metadata`. |
| `headers`, `authToken`, `credentials` | | none, none, `omit` | See [Authentication](#authentication). |
| `chatSessionKey`, `chatInputKey` | | `sessionId`, `chatInput` | The body keys, if the trigger expects others. |
| `storage` | | `local` | Where the session id persists with `loadPreviousSession`: `local`, `session` or `memory`. |
| `customCss` | | none | CSS added inside the widget. |
| `showPoweredBy` | | off | A small "Powered by KilasFlow" link under the composer. |
| `showErrorDetails` | | off | Show the server's explanation under an error message; see [Conversations and replies](#conversations-and-replies). |
| `onEvent` | | none | Receives `open`, `close`, `send`, `reply` and `error`, for analytics. |

A boolean attribute is on when present, unless its value is `"false"`.

## Theming

The widget renders in a shadow root, so your site's CSS cannot break it by
accident. You restyle it on purpose with custom properties, set on the
element or any ancestor:

```css
kilasflow-chat {
	--kf-chat-accent: #4f46e5;
	--kf-chat-accent-text: #ffffff;
	--kf-chat-radius: 12px;
	--kf-chat-font-family: system-ui, sans-serif;
}
```

The colours are `--kf-chat-accent`, `-accent-text`, `-background`,
`-surface`, `-text`, `-text-muted`, `-border`, `-input-border`, `-user-background`,
`-user-text`, `-bot-background`, `-bot-text`, `-error-background`,
`-error-text`, `-link`, `-code-background` and `-focus`; the shape and size
are `--kf-chat-font-family`, `-font-size`, `-radius`, `-bubble-radius`,
`-spacing`, `-width`, `-height`, `-max-width`, `-offset`, `-toggle-size` and
`-z-index`. The default light and dark palettes keep text at 4.5:1 contrast
or better; check your own colours against the same bar.

Beyond the properties, these parts can be styled with `::part()`: `toggle`,
`panel`, `header`, `welcome`, `messages`, `message`, `message-user`,
`message-bot`, `message-error`, `composer`, `input`, `send` and `footer`.
`customCss` reaches everything else, which is how the hosted page is
restyled; its class names are not a stable interface.

## Authentication

The trigger's **Authentication** decides who may chat, and with it what each
request must carry. The hosted page needs nothing from you in any mode; an
embed sends what the table says.

| Trigger's authentication | Hosted page | Embedded widget |
| --- | --- | --- |
| **None** | Nothing. | Nothing. |
| **Basic auth** | The browser asks for the user name and password of the trigger's credential, then sends them with every message (`credentials: 'same-origin'`). | Not suited: the password would have to sit in your page, in `headers`. Use KilasFlow user auth with an embed token instead. |
| **KilasFlow user auth** | The visitor's KilasFlow session cookie. A visitor who is not signed in gets a sign-in page that brings them back to the chat. | An embed session token for the workflow, from your backend, in `authToken`. |

For **KilasFlow user auth** on your own site, your backend mints an
[embed session](/guides/embed-sessions/) with the tenant's API key: the
chat's workflow as its subject, the `workflow:run` scope (a message is a run)
and your page's exact origin. The widget sends it as
`Authorization: Bearer <token>`. `authToken` takes a function, called and
awaited before every request, so it can hand out a fresh token as each one
nears its `expiresAt`:

```js
createChat({
	webhookUrl: 'https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f',
	authToken: async () => {
		// Your endpoint, which mints an embed session for the signed-in visitor.
		const response = await fetch('/api/chat-token', { method: 'POST' });
		return (await response.json()).token;
	}
});
```

A token is checked on every message: from another origin than it was minted
for, without `workflow:run`, or for another workflow, the message is a `401`
and the widget says the chat needs a sign-in. Never put a tenant API key or
another long-lived secret in a page: anyone who opens it can read it.

The other connection options are there for a chat behind your own gateway:
`headers` adds the same headers to every request, and `credentials` is
`fetch`'s cookie mode. Its default, `omit`, sends no cookies from an embed;
the hosted page uses `same-origin`.

## CORS and allowed origins

An embed runs on your site's origin and calls the trigger on the instance's,
so the browser asks the instance first (a CORS preflight): the messages are
JSON, and a token adds an `Authorization` header. The trigger's **Allowed
origins (CORS)** decides the answer. `*`, the default, allows any site; a
list (`https://shop.example, https://www.shop.example`) allows only the sites
it names, and the request headers the preflight asks for come with that
allowance. For a site the list does not name, the preflight answers without
an allowance and the browser never sends the message: the widget shows "The
chat could not be reached" with a Retry button, and nothing runs.

The list decides which sites may send messages at all, not only which may
read the answers. A message with files is a form post that a browser sends
without a preflight; from a site the list does not name, the chat refuses it
with `403` before anything runs or is counted, and does the same for any
message whose `Origin` it does not allow. The hosted page needs no allowance:
it is on the instance's own origin, which may always send messages. That is
`server.public_url`'s origin when it is set, otherwise the request's. Set
`server.public_url` on an instance the internet can reach, so that no other
name pointed at it passes for it; a proxy that rewrites `Host` (nginx without
`proxy_set_header Host $host`, Vite's `changeOrigin`) needs it too. A request
with no `Origin`, from a server or `curl`, is not limited by the list, since
such a caller can claim any origin; the trigger's **Authentication** is what
limits those.

Write list entries as a browser sends an origin: no default port
(`https://shop.example`, not `:443`) and an internationalized domain name in
punycode (`https://xn--bcher-kva.example`).

The same list decides which sites may frame the hosted page, as the
[Chat Trigger page](/concepts/chat-trigger/#browsers-cors-and-framing)
describes.

The widget's own files are public and served with
`Access-Control-Allow-Origin: *`, which module scripts need when loaded from
another origin. If your site sets its own Content-Security-Policy, allow the
instance's origin in `script-src` (to load the widget) and in `connect-src`
(to send messages).

## Conversations and replies

Every conversation has a session id, which the workflow's memory is keyed
by. By default the widget keeps it only for as long as it is mounted: a
reload, a remount or the next person at a shared computer starts a fresh
conversation that the agent cannot continue. With `loadPreviousSession` the
id is kept per webhook URL in `localStorage` (or where `storage` says), so a
visitor who comes back is in the same conversation and sees its earlier
messages again; turn it on only where one browser means one person. The
header's new conversation button starts a fresh session either way.

With **Show earlier messages** set to **From memory**, the trigger reads the
conversation from the memory wired into it (the one the agent writes to);
with **From a workflow run** the workflow answers the load itself. Either way
the widget needs `loadPreviousSession`; with it off the trigger is never asked.
The hosted page turns it on for you.

Streaming takes both halves. The trigger's **Response mode** set to
**Streaming** answers with the agent's text as it is written, as
newline-delimited JSON; the widget's `streaming` option reads that answer as
it arrives. A widget without `streaming` still reads a streamed answer, but
shows the reply once it is complete; a widget with `streaming` against a
trigger that answers when the workflow finishes shows the reply whole. Only
a workflow's AI Agents stream.

**Using Respond to Chat nodes** answers in the same format, so it takes the
`streaming` option too. Without it the widget holds every message back until the
workflow finishes or asks a question. A Respond to Chat node set to wait asks in
the chat, and the visitor's next message answers it: nothing is needed in the
widget for that, but the question belongs to the session, so a page that is
reloaded while it waits loses it unless `loadPreviousSession` keeps the session id
(see [Respond to Chat](/concepts/chat-trigger/#waiting-for-the-visitors-reply)).

With `streaming`, each node that streams text gets its own reply bubble, in
the order the nodes started, and a typing indicator shows until the first
words arrive. A reply that fails shows a message for people, worded by the
HTTP status (never the server's error page), with a Retry button that sends
the same message again. The server's own explanation (the `detail` of a 4xx
answer, the text of a streamed error) is written for you, not for visitors,
and can name the workflow's internals, so the visitor sees it only when you
set `showErrorDetails`; a 5xx explanation is never shown. Your `onEvent`
handler receives it as `error.detail` either way. Replies are rendered as a safe subset of markdown,
tables included, built as DOM nodes: HTML in a reply shows as text, and only
`http`, `https` and `mailto` links are made clickable, also when a reply holds the
bare address.

Keyboard: Enter sends, Shift+Enter starts a new line, Up in an empty box
brings back what you sent before, and Escape closes the window.

## Without the widget

The same module exports the protocol on its own, for a chat interface of your
own: `sendMessage` posts one message and resolves with the reply (calling
`onUpdate` as a stream arrives), `loadPreviousSession` fetches a session's
history, and `readNdjsonStream` reads any newline-delimited JSON body.

```js
import { sendMessage } from 'https://kf.example.com/chat-widget/v1/index.js';

const reply = await sendMessage(
	{ sessionId: crypto.randomUUID(), chatInput: 'What are your opening hours?' },
	{ webhookUrl: 'https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f', streaming: true }
);
console.log(reply.messages.map((message) => message.text).join('\n\n'));
```

## Versions and caching

The version is part of every path: a page that loads
`/chat-widget/v1/element.js` keeps the `v1` interface for as long as the
instance serves it. The files are cached for an hour and revalidated by ETag,
so an upgrade of the instance reaches every embedding site within that hour.
Anything else under `/chat-widget/` answers 404.

The trigger itself, its settings, the protocol and how a workflow answers are
described on the [Chat Trigger](/concepts/chat-trigger/) page; routes and the
guards every trigger shares, in [Triggers and webhooks](/concepts/webhooks/).
