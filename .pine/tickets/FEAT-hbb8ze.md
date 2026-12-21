---
id: FEAT-hbb8ze
title: 'Chat widget: @kilaslab/flow-chat web component and hosted page script'
status: done
priority: high
labels:
    - chat
    - ai
    - embed
    - sdk
parent: EPIC-tbt30a
created: "2026-12-21T16:41:40Z"
updated: "2026-12-21T16:41:40Z"
---

## Scope

The browser half of the public Chat Trigger: the widget a visitor talks to,
in two forms from one codebase. `@kilaslab/flow-chat` (`sdk-chat/`, private
until the maintainers decide to publish) is a framework-free TypeScript package
compiled with plain `tsc` into ES modules with no runtime dependencies. The
same modules are committed under `internal/chatwidget/assets/v1`, embedded in
the binary and served at `/chat-widget/v1/<file>`, so the hosted chat page
(`hosted.js`) and any site embedding the chat (`element.js`, `index.js`) load
the widget from the instance that runs the trigger.

It is a clean-room implementation against the protocol the server half
speaks (`sendMessage` JSON or multipart, `loadPreviousSession` returning
LangChain-serialized messages, NDJSON stream chunks `begin`/`item`/`end`/
`error`/`reset` keyed by `metadata.nodeId`). No code, CSS, text or icon was
taken from n8n's chat package.

## Acceptance criteria

- [x] `createChat(options)` mounts the widget in an open shadow root and returns `{ open, close, toggle, destroy, newSession, send, element }`; `window` mode is a toggle button opening a ~380×600 panel that fills the screen below 480 px, `fullscreen` fills its target.
- [x] `<kilasflow-chat>` (registered by `element.js` or `defineChatElement(tagName)`) maps `webhook-url`, `mode`, `title`, `subtitle`, `placeholder`, `streaming`, `load-previous-session`, `show-welcome-screen` and `theme`, takes the rest through `.options`, switches theme without a remount and keeps its chat when moved.
- [x] Options: welcome screen, initial messages (never sent), previous-session history, every string through `i18n`, streaming, file uploads with a client-side MIME and size check, metadata, renamed body keys, headers, `authToken` (string or function awaited per request), `credentials`, theme (light/dark/auto), `customCss`, session `storage` with a memory fallback, `showPoweredBy`, `onEvent`.
- [x] Streaming: NDJSON read across split lines and split UTF-8, keep-alives and invalid lines skipped, one bubble per `nodeId` in order of first appearance, `reset` discards the streamed text, `error` ends the reply with an error bubble, a plain JSON answer to a streaming request falls back to a whole reply, the typing indicator shows until the first item.
- [x] Errors show status-specific text (401/403/404/413/415/429/5xx) and never a server's HTML, with Retry; an in-flight request is aborted on destroy and on a new conversation, and late chunks of an aborted reply are dropped.
- [x] Replies render as safe markdown built from DOM nodes (the editor's chat parser, ported with its tests); links only for http, https and mailto; copy button with Copied/failed feedback.
- [x] Composer: Enter sends, Shift+Enter is a newline, IME composition respected, Up/Down recall sent messages, auto-growing textarea, file chips with remove buttons, send disabled while empty or sending; auto-scroll unless the reader scrolled up.
- [x] Accessibility: dialog/region labelling, a polite log for messages, focus into the panel on open and back to the toggle on close, Escape closes, visible focus rings, reduced motion, 4.5:1 text contrast in both themes.
- [x] `hosted.js` reads `#kilasflow-chat-config` defensively (wrong types fall back to defaults, nothing is evaluated), mounts full screen with `credentials: 'same-origin'`, and shows a visible error for missing or malformed configuration; it needs no inline script, `eval` or cross-origin request (styles are `<style>` elements, icons inline SVG).
- [ ] Works under the hosted page's CSP in a browser. Not verified in this change: only jsdom ran it, and jsdom enforces no CSP. The end-to-end browser check comes with the server PR's e2e, which serves the real page with its real CSP.
- [x] `internal/chatwidget` serves exactly the embedded modules with `text/javascript`, nosniff, `Access-Control-Allow-Origin: *`, `Cross-Origin-Resource-Policy: cross-origin`, `Cache-Control: public, max-age=3600`, ETags and gzip; 404 for any other path (no listing, no traversal), 405 for methods other than GET and HEAD; mounted at `/chat-widget/` ahead of the SPA and outside the API auth gate.
- [x] `make chat-widget-build`, `chat-widget-test` and `chat-widget-check` (fails when the embedded copy differs from a fresh build), and a `chat-widget` CI job.
- [x] Docs: `guides/chat-widget` (hosted page, embedding, options, theming, auth, CORS), `sdk-chat/README.md`, CHANGELOG entries.

## Outcome

`sdk-chat/` holds the package (201 vitest cases in 11 files, across the
protocol, the stream reader, sessions, options, styles, markdown, the widget,
the element and the hosted entry); `internal/chatwidget` serves its build, held to the committed copy by
`make chat-widget-check` and to the embed by its Go tests. Not verified in a
real browser from this change: layout, animations and the hosted page under
its CSP were checked only through jsdom and by reading the stylesheet, so the
first end-to-end run against the server half should include a visual pass.
