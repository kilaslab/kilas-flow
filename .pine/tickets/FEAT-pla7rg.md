---
id: FEAT-pla7rg
title: Respond to Chat node and the Chat Trigger's responseNodes mode
status: done
priority: high
labels:
    - chat
    - webhook
    - nodes
    - n8n-parity
parent: EPIC-tbt30a
created: "2026-12-21T18:30:00Z"
updated: "2026-12-21T18:45:00Z"
---
# Description

FEAT-7patfk opened the Chat Trigger to the public but refused n8n's fourth response mode, `responseNodes`, by name, because the node it answers through did not exist. n8n's Respond to Chat node lets a workflow say several things in one conversation and hold the conversation open for the visitor's answer (ask for an order number, wait, look it up, answer), which is how many n8n chat workflows are built. Without it such a workflow imported as a chat that could not be activated.

This ticket adds the node (`kilasflow.respondToChat`, `nodes/respond_to_chat.go`) and the mode at the public chat boundary (`internal/webhook/chat_response_nodes.go`), with the engine's new chat wait (`engine.WaitModeChat`).

# Acceptance Criteria

- [x] The node takes n8n's keys: `message` (required), `operation` `send` or `sendAndWait`, `options.memoryConnection`, and the first version's `waitUserReply` flag; a reply type other than `freeText`, an unknown operation and a non-boolean switch are refused when the workflow is saved.
- [x] The node runs once per batch, reading the message from the first item; `send` hands the message over as a `chat.message` event, which the runner keeps as the node's trace row response, and passes every item on unchanged.
- [x] A run not started by a Chat Trigger, or by one whose response mode is not `responseNodes`, fails the node by name before anything is said.
- [x] `sendAndWait` suspends the run as a chat wait with the message kept in the checkpoint (`engine.ChatPauseOf`); it is refused inside a called sub-workflow and on the canvas, before anything is said or stored.
- [x] With `options.memoryConnection` a memory input appears (`PortsFor`, mirrored in the editor's `ports.ts` and pinned by the ports golden), and the message is appended to the wired memory as the AI's turn under the memory's session key; offered but unwired, nothing is stored.
- [x] The Chat Trigger accepts `responseNodes`; the public chat answers in the streaming wire format, one `begin`/`item`/`end` per message in the order sent, read from the run's record, ending when the run finishes or pauses on the chat; the hosted page reads it as a streaming chat.
- [x] The session's next message resumes a run waiting on the chat as the waiting node's output (the reply merged onto the node's items); nothing else resumes it (the resume URL answers 404 `wait.chat`, and the waiting links show no resume URL); two racing messages resume it once and the loser is 409; a message with files is 415 while the run waits; an expired or finished run is not resumed and the message starts a new run.
- [x] Tests: node-level (`nodes/respond_to_chat_test.go`) for validation, refusals, the event, pass-through, the suspend and checkpoint, the sub-workflow and canvas refusals and the memory append; boundary-level (`internal/webhook/chat_response_nodes_internal_test.go`) for streaming, resume, the 409 race and expiry.
- [x] Docs (concepts/chat-trigger, "Respond to Chat"), CHANGELOG `[Unreleased]` entry, node catalogue and docs facts regenerated.

# Notes

Known limitations, documented on the Chat Trigger page:

- Messages are read from the run's record, so they reach the chat when the run pauses or finishes, all at once, not as each node runs.
- A chat wait lasts the default 24 hours (`engine.DefaultApprovalTTL`); n8n's `options.limitWaitTime` is not read. An unanswered wait fails the run and the session's next message starts a new one.
- Only free-text replies: n8n's approval and form reply types are refused.
- The canvas Chat panel does not show Respond to Chat messages; it answers with the newest item that has an `output` or a `text`, as it does for every chat. A waiting Respond to Chat fails a canvas run.
- A session remembers its last run for `engine.MaxWaitTTL` (7 days) as a delivery claim under `chat-session:<sessionId>`; a lookup failure degrades to starting a new run.
- A Respond to Chat node in a sub-workflow called from a chat fails, because the run's trigger is the sub-workflow's own (`engine.Request.Trigger`), not the chat.
