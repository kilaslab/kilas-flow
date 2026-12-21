---
id: FEAT-rwitwa
title: "Canvas chat: n8n-style bottom dock with chat and logs"
status: doing
priority: high
labels:
    - editor
    - chat
    - ux
    - n8n-parity
parent: EPIC-tbt30a
created: "2026-12-21T09:00:00Z"
updated: "2026-12-21T09:00:00Z"
---

# Description

The editor's test chat for a Chat Trigger was a floating card in the canvas's bottom-right corner, opened from a "Chat" pill, and the AI logs were a separate collapsible strip under the canvas. Someone coming from n8n looks for one docked panel under the canvas: the conversation on the left, the run it started on the right, and an "Open chat" button beside "Execute workflow". This ticket replaces the card and the strip with that dock, in KilasFlow's own visual language. It is a clean-room reimplementation from a description of n8n's behaviour; no n8n code, CSS or text is used.

# Acceptance Criteria

- [ ] One dock under the canvas, the width of the canvas, replaces the AI logs strip. With a chat trigger it has a Chat column (default 380 px, at least 280 px, resizable with the pointer or the arrow keys) and a Logs column; without one it shows the AI logs alone and appears exactly when the AI logs strip used to.
- [ ] A header strip names each column; a click on a header or on the chevron collapses or expands the whole dock, and collapsed it is only the strip. The dock's top edge resizes its height (180 px to 70 % of the editor, arrow keys too), and the height, the chat width and the open state persist in localStorage.
- [ ] The Chat column's header shows the session as `Session <first 5>…` (click copies the whole id, the title shows it, copied and failed feedback) and a reset button that rotates the session and clears the conversation. The old close and expand buttons are gone.
- [ ] User messages sit right in a filled bubble with Send again and Copy to input on hover or focus; assistant replies sit left with no bubble, rendered with ChatMarkdown, tool steps above them, a meta line (duration, Show in logs, View execution) and Copy on hover or focus. Errors keep today's rendering and add Try again.
- [ ] The input says ↑ recalls the previous message: ↑ with the caret at the start (or an empty input) steps back through what the session sent, ↓ steps forward and back to the draft; Enter sends, Shift+Enter breaks the line, IME composition is respected. The unsaved and busy notices, the live streaming text, the thinking/using-tool indicator with its counter and the focus behaviour stay.
- [ ] The Logs column lists the node runs of the latest run (or of the message whose meta line was picked) in run order with a status icon, the node's icon, its name and its duration, updating live from the run's events; a row selects its node on the canvas and opens the inspector. The AI calls browser of that run sits beside the list; an empty state shows before the first run.
- [ ] The canvas's bottom centre has Execute workflow for executable triggers and, with a chat trigger, Open chat (Hide chat while the dock is open). With only a chat trigger, Open chat is the filled button and Execute is not shown; the toolbar's Execute still opens the chat. The corner Chat pill is gone.
- [ ] The Chat Trigger node shows an Open chat button on hover, focus and selection that opens the dock and focuses the input; it is keyboard reachable, and the node's toolbar no longer offers Execute step for it.
- [ ] Reduced motion, both themes and a narrow window (below lg the dock shows one column at a time) are handled; every string is in en and id.
- [ ] Unit tests cover recall, copy feedback, the session's send/repost/copy-to-input/retry, the dock's clamps and persistence, and the run overview; e2e specs cover the dock (unverified locally: no browser in the sandbox); showcase scene 36 shows the dock with a conversation and a filled overview.

# Notes

The run overview reads only `node.*` and `execution.*` events, so a streaming model's token deltas never re-render the list.
