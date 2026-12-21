---
title: Chat widget and hosted chat
description: Put a Chat Trigger in front of people, on the page KilasFlow hosts for it or as a widget on your own site. Loading, options, theming, authentication and CORS.
---

A workflow that starts with a **Chat Trigger** answers chat messages over
HTTP. Two ways put it in front of people, and both run the same widget:

- the **hosted chat page**, a full-screen chat KilasFlow serves for the
  trigger, which you link to as it is;
- the **embedded widget**, a chat button or panel on your own site, talking
  to the trigger from there.

Every instance serves the widget's JavaScript at `/chat-widget/v1/`. Nothing
needs installing: a page loads it from the instance that runs the workflow,
so the widget always matches that instance's trigger. The source is the
`@kilaslab/flow-chat` package in `sdk-chat/` of the repository; it is not
published to npm.

## The hosted chat page

The hosted page is the quickest way to share a chat: a link that opens a
full-screen conversation. The server writes the trigger's settings into the
page as JSON, and `/chat-widget/v1/hosted.js` reads them and mounts the chat.
The settings it reads are the title, subtitle, input placeholder and the
label of the welcome screen's button (`i18n`), whether to show that welcome
screen (`showWelcomeScreen`), the replies shown before anyone writes
(`initialMessages`), whether to reload a returning visitor's conversation
(`loadPreviousSession`), file uploads and their allowed types
(`allowFileUploads`, `allowedFilesMimeTypes`), `streaming`, and `customCss`
to restyle the page.

The page and the trigger share an origin, so the chat sends the browser's
credentials for that origin with every message: a trigger protected by basic
auth, or by a KilasFlow session, works on its hosted page without any token.

The page is served with a strict Content-Security-Policy: scripts only by
nonce, styles only inline, requests only to its own origin, no images or fonts
from elsewhere. The widget needs nothing more. Settings that cannot be read,
or a page without a usable webhook URL, show a visible "This chat is
unavailable" notice rather than an empty page.

## Embed the widget on your site

Load the custom element from your instance and place it where the chat
belongs. In the default `window` mode it is a round button in the bottom-right
corner that opens a floating panel; below 480 px of screen width the open
panel fills the screen.

```html
<script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>

<kilasflow-chat
  webhook-url="https://kf.example.com/webhook/support"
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
	webhookUrl: 'https://kf.example.com/webhook/support',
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
| `i18n.title`, `i18n.subtitle`, `i18n.inputPlaceholder` | `title`, `subtitle`, `placeholder` | English | Every other visible or announced string is in `i18n` too. |
| `showWelcomeScreen` | `show-welcome-screen` | off | A start screen with a button before the conversation. |
| `loadPreviousSession` | `load-previous-session` | off | Show a returning visitor's earlier messages. |
| `streaming` | `streaming` | off | Show the reply as the workflow streams it. |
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

What a request must carry depends on how the trigger is protected.

- **A token from your backend.** `authToken` takes a function, called and
  awaited before every request, whose result is sent as
  `Authorization: Bearer <token>`. Mint short-lived tokens on your server for
  the signed-in visitor; a long-lived secret in a page is readable by anyone
  who opens it.
- **Fixed headers.** `headers` adds the same headers to every request.
- **Cookies.** `credentials` is `fetch`'s mode. The default, `omit`, sends no
  cookies from an embed; the hosted page uses `same-origin`.

```js
createChat({
	webhookUrl: 'https://kf.example.com/webhook/support',
	authToken: async () => {
		const response = await fetch('/api/chat-token', { method: 'POST' });
		return (await response.json()).token;
	}
});
```

## CORS and allowed origins

An embed runs on your site's origin and calls the trigger on the instance's,
so the browser asks the instance first (a CORS preflight): the messages are
JSON, and a token adds an `Authorization` header. The trigger has to allow
your site's origin, and the `Authorization` header when you send one, or the
browser refuses the reply before the widget sees it. The hosted page needs no
such allowance: it is on the trigger's own origin.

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

With `streaming`, each node that streams text gets its own reply bubble, in
the order the nodes started, and a typing indicator shows until the first
words arrive. A reply that fails shows a message for people, worded by the
HTTP status (never the server's error page), with a Retry button that sends
the same message again. The server's own explanation (the `detail` of a 4xx
answer, the text of a streamed error) is written for you, not for visitors,
and can name the workflow's internals, so the visitor sees it only when you
set `showErrorDetails`; a 5xx explanation is never shown. Your `onEvent`
handler receives it as `error.detail` either way. Replies are rendered as a safe subset of markdown,
built as DOM nodes: markup in a reply shows as text, and only `http`, `https`
and `mailto` links are made clickable.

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
	{ webhookUrl: 'https://kf.example.com/webhook/support', streaming: true }
);
console.log(reply.messages.map((message) => message.text).join('\n\n'));
```

## Versions and caching

The version is part of every path: a page that loads
`/chat-widget/v1/element.js` keeps the `v1` interface for as long as the
instance serves it. The files are cached for an hour and revalidated by ETag,
so an upgrade of the instance reaches every embedding site within that hour.
Anything else under `/chat-widget/` answers 404.

The trigger itself, its URL and how a workflow answers are described in
[Triggers and webhooks](/concepts/webhooks/).
