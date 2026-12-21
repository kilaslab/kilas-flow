---
id: FEAT-rwitwa
title: "Canvas chat: n8n-style bottom dock with chat and logs"
status: done
priority: high
labels:
    - editor
    - chat
    - ux
    - n8n-parity
parent: EPIC-tbt30a
created: "2026-12-21T09:00:00Z"
updated: "2026-12-21T10:30:00Z"
---

# Description

The editor's test chat for a Chat Trigger was a floating card in the canvas's bottom-right corner, opened from a "Chat" pill, and the AI logs were a separate collapsible strip under the canvas. Someone coming from n8n looks for one docked panel under the canvas: the conversation on the left, the run it started on the right, and an "Open chat" button beside "Execute workflow". This ticket replaces the card and the strip with that dock, in KilasFlow's own visual language. It is a clean-room reimplementation from a description of n8n's behaviour; no n8n code, CSS or text is used.

# Acceptance Criteria

- [x] One dock under the canvas, the width of the canvas, replaces the AI logs strip. With a chat trigger it has a Chat column (default 380 px, at least 280 px, resizable with the pointer or the arrow keys) and a Logs column; without one it shows the AI logs alone and appears exactly when the AI logs strip used to.
- [x] A header strip names each column; a click on a header or on the chevron collapses or expands the whole dock, and collapsed it is only the strip. The dock's top edge resizes its height (180 px to 70 % of the editor, arrow keys too), and the height, the chat width and the open state persist in localStorage.
- [x] The Chat column's header shows the session as `Session <first 5>…` (click copies the whole id and the title shows it; a copy that worked shows a brief tick beside the label, and the app's toast says whether the copy worked, failure included — no inline "Copied" text, per FEAT-3ykb4v; its accessible name starts with the visible label) and a reset button that rotates the session and clears the conversation. The old close and expand buttons are gone.
- [x] User messages sit right in a muted bubble (the `bg-muted` surface) with Send again and Copy to input on hover or focus; assistant replies sit left as plain text with no bubble, rendered with ChatMarkdown, tool steps above them, a meta line (duration, Show in logs, View execution) and Copy on hover or focus, which shows a tick while the toast confirms. Errors sit in a bordered danger card, as before, and add Try again.
- [x] The input says ↑ recalls the previous message: ↑ with the caret at the start (or an empty input) steps back through what the session sent, ↓ steps forward and back to the draft; Enter sends, Shift+Enter breaks the line, IME composition is respected. The unsaved and busy notices, the live streaming text, the thinking/using-tool indicator with its counter and the focus behaviour stay.
- [x] The Logs column lists the node runs of the latest run (or of the message whose meta line was picked) in run order with a status icon, the node's icon, its name and its duration, updating live from the run's events; a row selects its node on the canvas and opens the inspector. The AI calls browser of that run sits beside the list; an empty state shows before the first run.
- [x] The canvas's bottom centre has Execute workflow for executable triggers and, with a chat trigger, Open chat (Hide chat while the dock is open). With only a chat trigger, Open chat is the filled button and Execute is not shown; the toolbar's Execute still opens the chat. The corner Chat pill is gone.
- [x] The Chat Trigger node shows an Open chat button on hover, focus and selection that opens the dock and focuses the input; it is keyboard reachable, and the node's toolbar no longer offers Execute step for it.
- [x] Reduced motion, both themes and a narrow window (below lg the dock shows one column at a time) are handled; every string is in en and id.
- [x] Unit tests cover recall, copy feedback, the session's send/repost/copy-to-input/retry, the dock's clamps and persistence, and the run overview; e2e specs cover the dock (unverified locally: no browser in the sandbox); showcase scene 36 shows the dock with a conversation and a filled overview.

# Notes

The run overview folds `node.*` and `execution.*` events one at a time (`LiveRunFold`), so neither a long loop nor a streaming model's token deltas make the list do more than redraw the row an event is about.

The conversation lives in a `ChatSession` owned by the dock rather than by the Chat column, so collapsing the dock (which unmounts the column) keeps the messages and a reply still running. Only the explicit Open chat actions (the canvas button, the trigger's button, Execute on a chat-only graph) move focus into the input; the dock opening because a run made its first AI call does not, so a run started elsewhere never steals focus.

The Playwright specs (`e2e/tests/canvas-chat-dock.spec.ts`, the updated `editor-chat.spec.ts` and `ai-logs.spec.ts`) and showcase scene 36 were written without a browser to run them in: they typecheck and list, and still need a CI run.

# Related Files

- web/src/lib/components/workflow-editor/logs-dock.svelte, chat-column.svelte, logs-column.svelte
- web/src/lib/workflow-editor/chat-session.svelte.ts, chat-history.ts, copy-feedback.svelte.ts, logs-dock.svelte.ts, run-log.svelte.ts, run-overview.ts
- web/src/lib/components/workflow-editor/workflow-editor.svelte (mount points), canvas-node.svelte (the trigger's Open chat)
- e2e/tests/canvas-chat-dock.spec.ts, e2e/helpers/scripted-model.ts, e2e/showcase/tour.spec.ts (scene 36)
