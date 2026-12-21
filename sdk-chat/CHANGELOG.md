# Changelog

Every entry states whether it is **additive** (new surface, existing callers
unaffected), a **fix** (behavior brought in line with what was documented), or
**breaking** (an existing caller must change). The package is not published
yet (`"private": true`); every KilasFlow instance serves its modules at
`/chat-widget/v1/`.

## Unreleased

- **Additive**: `createChat(options)` mounts the chat widget for a Chat
  Trigger and returns `{ open, close, toggle, destroy, newSession, send,
  element }`. `window` mode is a round button that opens a floating panel
  (full screen below 480 px); `fullscreen` fills its target. Options cover the
  welcome screen, initial messages, previous-session history, streaming, file
  uploads with a client-side type and size check, metadata, renamed body keys,
  headers, a bearer `authToken` (a function is awaited before every request),
  `credentials`, `theme`, `customCss`, session `storage`, `showPoweredBy`,
  every string through `i18n`, and an `onEvent` hook.
- **Additive**: the session id is kept in `storage` only with
  `loadPreviousSession`; without it the id lives for one mount, so the next
  person on a shared device starts a fresh conversation. The server's own
  error explanations reach the visitor only with `showErrorDetails` (never
  for a 5xx). A status region announces finished replies and copies
  (`i18n.replyReceived`, `copyReply`), an empty reply says so
  (`i18n.noReply`), and the message box's outline is themed by
  `--kf-chat-input-border` at 3:1 contrast.
- **Additive**: `<kilasflow-chat>`, registered by importing `element.js` or by
  `defineChatElement(tagName)`, maps `webhook-url`, `mode`, `title`,
  `subtitle`, `placeholder`, `streaming`, `load-previous-session`,
  `show-welcome-screen` and `theme` onto the options and takes the rest
  through `.options`.
- **Additive**: `sendMessage`, `loadPreviousSession` and `readNdjsonStream`
  speak the trigger's protocol without the UI; `ChatRequestError` says why a
  request failed.
- **Additive**: `hosted.js` mounts the chat described by the hosted page's
  JSON configuration, and shows a visible error instead of a blank page when
  that configuration is missing or malformed.
- **Additive**: the widget renders in a shadow root, themed through
  `--kf-chat-*` custom properties and `::part()` names, with light, dark and
  automatic themes whose text meets 4.5:1 contrast. Replies render as safe
  markdown built from DOM nodes; links open only for `http`, `https` and
  `mailto`.
