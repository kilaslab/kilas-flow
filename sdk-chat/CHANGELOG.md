# Changelog

Every entry states whether it is **additive** (new surface, existing callers
unaffected), a **fix** (behavior brought in line with what was documented), or
**breaking** (an existing caller must change). The package is not published
yet (`"private": true`); every KilasFlow instance serves its modules at
`/chat-widget/v1/`.

## Unreleased

- **Additive**: a `429` with the code `monthly_execution_limit_reached` shows
  `errorUnavailable` ("This chat is not taking messages at the moment"), and `error`
  events and `ChatRequestError` carry the server's `code`.
- **Additive**: `createChat(options)` mounts the chat widget for a Chat
  Trigger and returns `{ open, close, toggle, destroy, newSession, send,
  element }`. `window` mode is a round button that opens a floating panel
  (full screen below 480 px); `fullscreen` fills its target. Options cover the
  welcome screen, initial messages, previous-session history, streaming, file
  uploads with a client-side type and size check, metadata, renamed body keys,
  headers, a bearer `authToken` (a function is awaited before every request),
  `credentials`, `theme`, `customCss`, session `storage`, `showPoweredBy`,
  every string through `i18n`, and an `onEvent` hook.
- **Additive**: replies render markdown tables (scrolling inside the bubble
  when they are wide), horizontal rules and `~~struck~~` text, and a bare
  `http(s)` address is a link.
- **Additive**: `indonesianI18n` is every string in Indonesian, to pass as
  `i18n`. The hosted chat page uses it for a visitor whose browser asks for
  Indonesian, and keeps the texts the workflow's author wrote.
- **Breaking**: `storage` now applies only with `loadPreviousSession`.
  Without it the session id lives for one mount and nothing is read from or
  written to the browser, so the next person on a shared device starts a
  fresh conversation. A page that relied on `storage` alone to continue a
  conversation across reloads must also set `loadPreviousSession`.
- **Additive**: the server's own error explanations reach the visitor only
  with `showErrorDetails` (never for a 5xx). A status region announces copies
  and the end of a streamed reply (`i18n.replyReceived`, `copyReply`); a reply
  that arrives whole, and the notice that a reply was empty
  (`i18n.noReply`), are read out by the message log. The message box's
  outline is themed by `--kf-chat-input-border` at 3:1 contrast.
- **Additive**: `<kilasflow-chat>`, registered by importing `element.js` or by
  `defineChatElement(tagName)`, maps `webhook-url`, `mode`, `title`,
  `subtitle`, `placeholder`, `streaming`, `load-previous-session`,
  `show-welcome-screen` and `theme` onto the options and takes the rest
  through `.options`. Assigning an equal `.options` object keeps the chat;
  assigning the object already set, after changing it in place, remounts.
- **Additive**: `sendMessage`, `loadPreviousSession` and `readNdjsonStream`
  speak the trigger's protocol without the UI; `ChatRequestError` says why a
  request failed. A whole reply whose own `type` is a chunk type
  (`{"type":"end","output":"Bye"}`) is read as a reply, not as a chunk.
- **Additive**: `hosted.js` mounts the chat described by the hosted page's
  JSON configuration, and shows a visible error instead of a blank page when
  that configuration is missing or malformed.
- **Additive**: the widget renders in a shadow root, themed through
  `--kf-chat-*` custom properties and `::part()` names, with light, dark and
  automatic themes whose text meets 4.5:1 contrast. Replies render as safe
  markdown built from DOM nodes; links open only for `http`, `https` and
  `mailto`.
