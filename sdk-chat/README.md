# @kilaslab/flow-chat

The browser chat widget for KilasFlow's **Chat Trigger**: a framework-free web
component and the script behind the trigger's hosted chat page. It renders in
a shadow root, so the host page's CSS cannot break it, and it talks to the
trigger over plain `fetch`: no runtime dependencies, no bundler needed.

> **Not on npm yet.** The package is marked `"private": true`; publishing it
> is the maintainers' decision. Every KilasFlow instance already serves the
> same modules at `/chat-widget/v1/`, which is the way to use it today.

## Load it from your instance

Every instance serves the widget's ES modules at
`https://<your instance>/chat-widget/v1/<file>`, with CORS open to any site.
The quickest embed is the custom element:

```html
<script type="module" src="https://kf.example.com/chat-widget/v1/element.js"></script>

<kilasflow-chat
  webhook-url="https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f"
  title="Support"
  subtitle="We usually answer within a minute."
></kilasflow-chat>
```

Or mount it from script and keep the controls:

```js
import { createChat } from 'https://kf.example.com/chat-widget/v1/index.js';

const chat = createChat({
	webhookUrl: 'https://kf.example.com/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f',
	initialMessages: ['Hi! How can we help?'],
	i18n: { title: 'Support', inputPlaceholder: 'Ask about your order…' },
	onEvent: (event) => console.debug('chat', event.type)
});

document.querySelector('#help')?.addEventListener('click', () => chat.open());
```

`webhook-url` is the chat's address: turn on **Make chat public** in the Chat
Trigger, activate the workflow and copy the address from the top of the trigger's
properties. The page calling it is on another origin, so list your site under the
trigger's **Allowed origins (CORS)**; the default, `*`, allows any.

## Options

| Option | Default | |
| --- | --- | --- |
| `webhookUrl` | required | The Chat Trigger's URL: `https://…` or a root-relative `/webhook/…`. |
| `target` | `document.body` | Element or selector to mount into. |
| `mode` | `'window'` | `window`: a round button bottom-right opening a 380×600 panel (full screen under 480 px). `fullscreen`: fills `target`. |
| `showWelcomeScreen` | `false` | A start screen with the title, subtitle and `i18n.getStarted`. |
| `initialMessages` | `[]` | Replies shown at the start. Never sent to the server. |
| `loadPreviousSession` | `false` | Keep the session id in `storage` and, on start, fetch and show the stored session's history. Off, the id lives only as long as the mount, so a reload or the next person on a shared device starts a fresh conversation. |
| `streaming` | `false` | Show the reply as it arrives (newline-delimited JSON). Turn it on when the trigger's response mode is **Streaming** or **Using Respond to Chat nodes**. |
| `allowFileUploads` | `false` | Show the attach button; files go as `multipart/form-data`. |
| `allowedFilesMimeTypes` | `''` (any) | `accept` syntax: `image/*, application/pdf, .csv`. |
| `maxFileSizeBytes` | none | Refuse larger files before sending. |
| `metadata` | none | Sent as `metadata` with every message. |
| `chatSessionKey` / `chatInputKey` | `sessionId` / `chatInput` | Body keys, if your trigger expects others. |
| `headers` | `{}` | Extra request headers. |
| `authToken` | none | A string, or a (possibly async) function called before every request; sent as `Authorization: Bearer …`. |
| `credentials` | `'omit'` | `fetch` credentials mode. The hosted page uses `'same-origin'`. |
| `theme` | `'auto'` | `light`, `dark`, or `auto` (follows `prefers-color-scheme`). |
| `customCss` | `''` | CSS appended inside the shadow root. |
| `storage` | `'local'` | Where the session id persists with `loadPreviousSession`: `local`, `session` or `memory`. Falls back to memory if the browser refuses storage. Unused otherwise. |
| `showPoweredBy` | `false` | A small "Powered by KilasFlow" footer link. |
| `showErrorDetails` | `false` | Show the server's explanation of a 4xx answer and a streamed error's text under the error message. Off, the visitor sees only the plain message; a 5xx explanation is never shown. `onEvent` gets the text either way. |
| `i18n` | English | Every visible or announced string; see `ChatI18n`. `indonesianI18n` is a full set in Indonesian. |
| `onEvent` | none | `open`, `close`, `send`, `reply` and `error` events, for analytics. |

`createChat` returns `{ open, close, toggle, destroy, newSession, send, element }`.
`send(text)` resolves when the reply has finished and never rejects; it is
ignored (and resolves at once) while a reply is in progress.

`<kilasflow-chat>` reads the attributes `webhook-url`, `mode`, `title`,
`subtitle`, `placeholder`, `streaming`, `load-previous-session`,
`show-welcome-screen` and `theme` (a boolean attribute is on unless its value
is `"false"`). Everything else goes through its `.options` property; an
attribute that is present wins. Assigning `.options` remounts the chat only
when a value other than `onEvent` and `authToken` changed (objects and arrays
compare by content, so re-assigning an equal object on every render is free,
and assigning the object already set, after changing it in place, always
remounts); those two are read from the latest assignment without a remount. `element.chat` is the mounted chat's handle.
To register under another tag, import `defineChatElement` from `index.js`.

## Theming

Set these custom properties on the widget's element or any ancestor:

| Property | What it styles |
| --- | --- |
| `--kf-chat-accent`, `--kf-chat-accent-text` | Toggle, send button, avatar and, by default, your messages |
| `--kf-chat-background`, `--kf-chat-surface` | Message area; header and composer |
| `--kf-chat-text`, `--kf-chat-text-muted`, `--kf-chat-border` | Text, secondary text, lines |
| `--kf-chat-input-border` | The message box's outline (keep it at 3:1 or more against the surface) |
| `--kf-chat-user-background`, `--kf-chat-user-text` | Your messages (default: the accent) |
| `--kf-chat-bot-background`, `--kf-chat-bot-text` | Replies |
| `--kf-chat-error-background`, `--kf-chat-error-text` | Error messages |
| `--kf-chat-link`, `--kf-chat-code-background`, `--kf-chat-focus` | Links, code, focus ring |
| `--kf-chat-font-family`, `--kf-chat-font-size` | Type |
| `--kf-chat-radius`, `--kf-chat-bubble-radius`, `--kf-chat-spacing` | Shape and spacing |
| `--kf-chat-width`, `--kf-chat-height`, `--kf-chat-max-width` | Window size; reading width in full screen |
| `--kf-chat-offset`, `--kf-chat-toggle-size`, `--kf-chat-z-index` | Window position |

The defaults keep text at 4.5:1 contrast or better in both themes; check
yours if you change them. For anything else, style these parts with
`::part()`: `toggle`, `panel`, `header`, `welcome`, `messages`, `message`,
`message-user`, `message-bot`, `message-error`, `composer`, `input`, `send`,
`footer`.

```css
kilasflow-chat {
	--kf-chat-accent: #4f46e5;
	--kf-chat-font-family: 'Inter', system-ui, sans-serif;
}
kilasflow-chat::part(message-bot) {
	font-size: 14px;
}
```

## Without the UI

The protocol helpers work on their own, for a custom interface:

```js
import { sendMessage, loadPreviousSession } from 'https://kf.example.com/chat-widget/v1/index.js';

const reply = await sendMessage(
	{ sessionId: crypto.randomUUID(), chatInput: 'Hello' },
	{ webhookUrl: '/webhook/3f9c2a7e5b1d4c8e9a0f6b2d7e1c4a5f', streaming: true, onUpdate: (partial) => render(partial.messages) }
);
```

`readNdjsonStream(response.body)` yields every JSON value of a
newline-delimited JSON body, across split reads and split UTF-8 characters.

## The hosted page

For a trigger set to serve its own page, the server renders a page with a
`#kilasflow-chat` container and its settings as JSON in
`<script type="application/json" id="kilasflow-chat-config">`, and loads
`/chat-widget/v1/hosted.js`, which reads them and mounts the chat full screen.
That page's CSP allows no inline script, no `eval` and no request to another
origin, and the widget needs none of them: styles are `<style>` elements in
the shadow root and icons are inline SVG.

## Security

Replies render through a small markdown parser into DOM nodes; nothing a reply
contains is ever assigned as HTML. Links open only for `http`, `https` and
`mailto` targets, in a new tab with `rel="noopener noreferrer nofollow"`. An
error page from a proxy is never shown; the visitor sees a plain message for
its status. The server's own explanation of a failure (a 4xx `detail`, a
streamed error's text) is written for the workflow's author, so it is shown
only with `showErrorDetails`, and a 5xx explanation never is.

## Development

```sh
pnpm install
pnpm check && pnpm test && pnpm build
```

From the repository root, `make chat-widget-build` builds and copies the
modules into `internal/chatwidget/assets/v1`, which the binary embeds;
`make chat-widget-check` fails when that copy is stale. Commit both.

Apache-2.0.
