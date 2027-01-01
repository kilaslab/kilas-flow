---
title: Chat widget
description: Put a workflow's chat on a page that KilasFlow hosts, or in a widget on your own site.
---

A workflow that starts with a [Chat Trigger](/concepts/chat-trigger/) can talk to the visitors
of your site, in a widget that you load from your KilasFlow. If you have no site for it, share
[a page that KilasFlow hosts](#share-a-hosted-page).

## Embed the widget on your site

Put this in your page, with the [chat's address](#give-the-chat-an-address) as `webhook-url`:

```html
<script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>

<kilasflow-chat
  webhook-url="https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f"
  title="Support"
  subtitle="We usually answer within a minute."
  show-welcome-screen
></kilasflow-chat>
```

You get a round button in the bottom right corner that opens the chat. On a screen narrower
than 480 pixels the chat fills it. There is no package to install.

![A shop’s website with the chat open in the bottom right corner](../../../assets/guides/chat-widget-light.webp)

## Give the chat an address

1. In the Chat Trigger, switch on **Make chat public**.
2. Set **Mode** to **Embedded chat widget** for your own site, or to **Hosted chat page** for a
   page to share.
3. For a widget, put your site under **Allowed origins (CORS)**.
4. Save and activate the workflow.

The address is now at the top of the trigger's settings, with a Copy button. It answers `404`
while the workflow or the chat is off, and stays the same when you switch them on again. Over
the API it is in `GET /api/v1/workflows/{id}/webhooks`, without the host.

## Share a hosted page

With **Mode** on **Hosted chat page**, the address opens a full-screen chat. You set it up in
the trigger: the title, the opening messages, a welcome screen, file uploads and **Custom
CSS**. The page follows the visitor's light or dark theme, and speaks English or Indonesian
after their browser. The words you wrote stay as they are.

## Control it from a script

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

`chat` has `open()`, `close()`, `toggle()`, `newSession()`, `send(text)` and `destroy()`.
`send` resolves when the reply has ended, and does nothing while another reply is coming.
With the element, use `element.chat` for these, and `element.options` for options without an
attribute. A changed option starts the chat again, except `authToken` and `onEvent`. If you
changed the options object itself, assign it once more.

## Options

| Option | Attribute | Default | What it does |
| --- | --- | --- | --- |
| `webhookUrl` | `webhook-url` | required | The chat's address. |
| `mode` | `mode` | `window` | `fullscreen` fills the parent element, which needs a height. |
| `target` | | `document.body` | The parent element for `createChat`, or its selector. |
| `i18n` | `title`, `subtitle`, `placeholder` | English | Every text: `title`, `subtitle`, `inputPlaceholder`, `getStarted` and the rest. `indonesianI18n` is a full set in Indonesian. |
| `showWelcomeScreen` | `show-welcome-screen` | off | A start screen with a button. |
| `initialMessages` | | none | Messages shown at the start. |
| `loadPreviousSession` | `load-previous-session` | off | Continues the visitor's [earlier conversation](#earlier-conversations). |
| `streaming` | `streaming` | off | Shows a [reply as it is written](#replies-as-they-are-written). |
| `theme` | `theme` | `auto` | `light`, `dark`, or the visitor's own. |
| `allowFileUploads` | | off | An attach button. Switch on **Allow file uploads** in the trigger too, or files are refused. |
| `allowedFilesMimeTypes` | | any | The types it takes, such as `image/*, .pdf`. |
| `maxFileSizeBytes` | | none | The largest file. |
| `metadata` | | none | Sent with every message. |
| `authToken` | | none | See [Who may chat](#who-may-chat). |
| `headers` | | none | Sent with every request. |
| `credentials` | | `omit` | The cookie mode of `fetch`. |
| `storage` | | `local` | Where the session id is kept: `local`, `session` or `memory`. |
| `chatSessionKey`, `chatInputKey` | | `sessionId`, `chatInput` | The names of these fields in the message. |
| `customCss` | | none | CSS inside the widget. |
| `showPoweredBy` | | off | A "Powered by KilasFlow" link. |
| `showErrorDetails` | | off | Shows visitors why the server refused a message. It can name parts of your workflow. |
| `onEvent` | | none | Gets `open`, `close`, `send`, `reply` and `error`, with the reason in `error.detail`. |

An attribute that is on or off is on when it is there, unless its value is `"false"`.

## Change the look

Your site's CSS does not reach into the widget. Set these properties on the element or
anything around it:

```css
kilasflow-chat {
	--kf-chat-accent: #4f46e5;
	--kf-chat-accent-text: #ffffff;
	--kf-chat-radius: 12px;
	--kf-chat-font-family: system-ui, sans-serif;
}
```

| Kind | Properties, each after `--kf-chat-` |
| --- | --- |
| Colours | `accent`, `accent-text`, `background`, `surface`, `text`, `text-muted`, `border`, `input-border`, `user-background`, `user-text`, `bot-background`, `bot-text`, `error-background`, `error-text`, `link`, `code-background`, `focus` |
| Size and shape | `font-family`, `font-size`, `radius`, `bubble-radius`, `spacing`, `width`, `height`, `max-width`, `offset`, `toggle-size`, `z-index` |

With `::part()` you can style `toggle`, `panel`, `header`, `welcome`, `messages`, `message`,
`message-user`, `message-bot`, `message-error`, `composer`, `input`, `send` and `footer`.
`customCss` reaches the rest, but the class names can change with a release.

## Who may chat

The trigger's **Authentication** decides:

| Authentication | Hosted page | Widget on your site |
| --- | --- | --- |
| **None** | Anyone with the address. | Anyone with the address. |
| **Basic auth** | The browser asks for the name and password. | Do not use it. The password would be in your page. |
| **KilasFlow user auth** | People signed in to the chat's own workspace. | Your own users, with a token from your backend. |

For the last one, your backend mints an [embed session](/guides/embed-sessions/) for the
chat's workflow, with the scope `workflow:run` and your page's origin. The widget asks for the
token before each request, so give it a new one when the old one is about to end:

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

If the token is wrong, the widget says that the chat needs a sign-in.

:::caution[Keep API keys out of the page]
Anyone who opens the page can read what is in it. Never put a tenant's API key or a password
in `authToken` or `headers`.
:::

## Allow your site

**Allowed origins (CORS)** in the trigger lists the sites that may send messages, such as
`https://shop.example, https://www.shop.example`. `*`, the default, is any site. From a site
that is not on the list the widget shows "The chat could not be reached", and nothing runs.

- Write the address as the browser does, without `:443`, and an international name in its
  `xn--` form.
- The list does not stop a program that sends no `Origin`, such as `curl`. Use
  **Authentication** for that.
- On a server that the internet can reach, set
  [`KILASFLOW_SERVER_PUBLIC_URL`](/guides/embedding/#operator-checklist). Without it the hosted
  page fails behind a proxy that rewrites `Host`, if the chat has a list.
- If your site has a Content-Security-Policy, add KilasFlow's address to `script-src` and
  `connect-src`.

## Earlier conversations

By default a reload starts a new conversation. To continue the old one, set two things: **Show
earlier messages** in the trigger, and `loadPreviousSession` in the widget. The hosted page sets
the second one itself.

The browser then keeps the conversation's id. Use this only where one browser is one person,
because the next visitor on a shared computer would see the conversation. [Whoever has the id
can read it](/concepts/chat-trigger/#earlier-messages).

## Replies as they are written

This too takes two settings. Set the trigger's **Response mode** to **Streaming** or **Using
Respond to Chat nodes**, and `streaming` in the widget. If only the trigger is set, the visitor
sees the whole reply at its end. Only AI Agent nodes stream their text.

With [Respond to Chat](/concepts/chat-trigger/#respond-to-chat), the workflow can also ask the
visitor a question and wait. Without `loadPreviousSession`, a reload loses that question. So
does a new token, unless you mint every token of one visitor with the same
[`actor`](/guides/embed-sessions/#name-the-user).

Replies can have Markdown, with tables and links. HTML shows as text. If a reply fails, the
visitor sees a short message and a Retry button.

## If the button is in the wrong place

The button and the chat have a fixed place in the window. An element around them with
`transform`, `filter`, `perspective` or `contain` changes that. Put the widget directly under
`<body>`.

## Without the widget

To build your own chat, use the functions behind it:

```js
import { sendMessage } from 'https://kf.example.com/chat-widget/v1/index.js';

const reply = await sendMessage(
	{ sessionId: crypto.randomUUID(), chatInput: 'What are your opening hours?' },
	{ webhookUrl: 'https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f', streaming: true }
);
console.log(reply.messages.map((message) => message.text).join('\n\n'));
```

`onUpdate` in the second argument is called as a stream arrives. `loadPreviousSession` gets a
conversation's messages, and `readNdjsonStream` reads a stream from any answer. The
[protocol](/concepts/chat-trigger/#sending-a-message) is on the Chat Trigger page.

After an upgrade of KilasFlow, browsers get the new widget within an hour. The interface under
`/chat-widget/v1/` stays the same.
