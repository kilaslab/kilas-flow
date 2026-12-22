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
updated: "2026-12-21T22:40:00Z"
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
- [x] The session's next message resumes a run waiting on the chat as the waiting node's output (the reply merged onto the node's items); nothing else resumes it (the resume URL answers exactly as for an unknown token, 404 `wait.not_found`, GET and POST, and the waiting links show no resume URL); two racing messages resume it once and the loser is 409; a message with files is 415 while the run waits; an expired or finished run is not resumed and the message starts a new run.
- [x] Tests: node-level (`nodes/respond_to_chat_test.go`) for validation, refusals, the event, pass-through, the suspend and checkpoint, the sub-workflow and canvas refusals and the memory append; boundary-level (`internal/webhook/chat_response_nodes_internal_test.go`) for streaming, resume, the 409 race and expiry.
- [x] Docs (concepts/chat-trigger, "Respond to Chat"), CHANGELOG `[Unreleased]` entry, node catalogue and docs facts regenerated.

# Review fixes (2026-12-21)

- [x] B1: another account's message with the same `sessionId` no longer resumes a run (key includes the account); the reply's `user` and `$chatFiles` are the replying caller's (`TestRespondToChatSessionBelongsToTheSignedInCaller`, `TestChatReplyOutputReplacesTheChatFields`).
- [x] S1: claim key hashed (`TestChatSessionKeyFitsTheDeliveryColumn`, `TestRenewDeliveryMovesTheClaimAndItsExpiry` with a 77-character key on SQLite and PostgreSQL).
- [x] S2: 409 while the session's run answers, 503 on store errors (`TestRespondToChatRefusesAMessageWhileTheRunStillAnswers`, `TestRespondToChatAnswers503WhenTheSessionCannotBeRead`, `TestRespondToChatRacingRepliesResumeOnce`).
- [x] S3: flush at the deadline and stream while running (`TestRespondToChatSendsWhatWasSaidBeforeTheDeadline`, `TestRespondToChatStreamsMessagesWhileTheRunWorks`).
- [x] S4: memory after an agent (`TestRespondToChatRemembersInTheChatSessionAfterAnAgent`).
- [x] S5: replies admitted like new messages, store calls bounded (`TestRespondToChatAdmitsAReplyLikeANewMessage`).
- [x] S6: claim after admission, released on queue failure, renewed per message (`TestRespondToChatRenewsTheSessionWithEveryMessage`).
- [x] S7: no wait in a retry or a loadPreviousSession run (`TestRespondToChatWaitsOnlyInARunAChatMessageStarted`, `TestRequestCarriesTheRunItRetries`).

# Review fixes, second round (2026-12-21)

- [x] The 409 window counts from the session's last message (the claim's expiry less its window, `ClaimDeliveryRecord`), not from node activity: busy right after a resume (`TestRespondToChatRefusesAMessageRightAfterAReplyResumedTheRun`), a new run once the stream gave up (`TestRespondToChatStartsAnewOnceTheStreamGaveUp`); the claim is renewed just before the resume.
- [x] A run waiting on a timer or a form answers 409 within the chat timeout of the last message, then a new run starts (`TestRespondToChatRefusesAMessageWhileTheRunWaitsOnATimer`).
- [x] Embed callers carry a subject (the host's actor, or the embed session) in the session key, never as the item's user (`TestRespondToChatKeepsEmbedEndUsersApart`, `TestChatCallersNameEachEmbedEndUser`).
- [x] A workflow with a Respond to Chat node saves its progress live whatever `saveExecutionProgress` says (`engine.ProgressPersisted`, `TestARespondToChatWorkflowAlwaysSavesItsProgress`).
- [x] The running poll reads only node runs with a response after the run's start (`NodeResponsesAfter`/`ChatMessagesAfter`; `TestNodeResponsesAfterReadsOnlyResponsesAfterTheSequence`, `TestRespondToChatPollsTheNarrowReadWhileTheRunWorks`).
- [x] `RenewDelivery` reports a missing row as `ErrNotFound`, and another tenant's call leaves the expiry (`TestRenewDeliveryMovesTheClaimAndItsExpiry`); a chat pause on a long wait extends the claim to the wait plus an hour (`ExtendDelivery`; `TestRespondToChatKeepsTheSessionForALongWait`, `TestClaimDeliveryRecordAnswersTheExpiryAndExtendOnlyLengthens`).
- [x] The claim is kept when the caller left mid-queue (`TestRespondToChatKeepsTheClaimWhenTheCallerLeftMidQueue`); renewal and release have their own accept time (`TestRespondToChatRenewsAndReleasesOnTheirOwnAcceptTime`); a reply while the server stops is 503 with Retry-After (`TestRespondToChatAdmitsAReplyLikeANewMessage`).
- [x] A chat ignores `deliveryIdHeader` (`TestAChatIgnoresADeliveryIDHeader`).

# Notes

Known limitations, documented on the Chat Trigger page:

- Messages are read from the run's record: while the run works the node runs that sent something are read again about once a second (so a message lands within about a second of being sent, not as the node runs), and at the chat timeout what was sent is flushed before the error. A workflow with a Respond to Chat node therefore always saves progress live.
- A chat wait lasts the default 24 hours (`engine.DefaultApprovalTTL`); n8n's `options.limitWaitTime` is not read (read since 2026-12-22, FEAT-m7qk3w). An unanswered wait fails the run and the session's next message starts a new one.
- Only free-text replies: n8n's approval and form reply types are refused.
- A session remembers its last run as a delivery claim under `chat-session:` + SHA-256 of the signed-in account, the embed subject and the `sessionId` (fits `delivery_id` varchar(128)), renewed with every message for 25 hours (the 24-hour chat wait and an hour for the run to reach it; `RenewDelivery`). When the stream sees the run pause on a wait that outlasts that, the claim is extended to the wait's expiry plus an hour (`ExtendDelivery`); a run that pauses after its stream gave up is not seen, and can still outlive the claim.
- The session's last message is derived as the claim's expiry less 25 hours (no migration). An extension over a wait derives a time at least 24 hours before the wait ends, so it never reads as busy after the wait. A message while the session's run is queued, running or waiting on a timer or form, within the chat timeout of that last message, is 409; after it the message starts a new run.
- An unreadable session (claim, wait or run) is 503, never a new run. A chat route on a legacy path label two tenants share (pre-000011) cannot claim, so such a responseNodes chat answers 503.
- The `sessionId` is the only capability for resuming a conversation (with the account, behind a sign-in); documented that it must not be guessable.
- A Respond to Chat node in a sub-workflow called from a chat fails, because the run's trigger is the sub-workflow's own (`engine.Request.Trigger`), not the chat.

# Follow-up: n8n import and export (2026-12-21)

`@n8n/n8n-nodes-langchain.chat` 1 to 1.3 now maps onto `kilasflow.respondToChat` (`internal/interop/n8n/respond_to_chat.go`, tests in `respond_to_chat_import_test.go`). Import: `message` (expressions carried), version 1's `waitUserReply` (written true when n8n left it out, its default) or 1.1+'s `operation` (`send` when left out), the other key dropped as n8n ignored it; `options.memoryConnection` and its `ai_memory` edge (an edge to a node without the option is dropped with a note). Notes: `options.limitWaitTime` (lossy when waiting: 24 hours here), `autoSaveHighlightedData` (dropped), a non-free-text `responseType` while waiting (blocking, carried so the node refuses it), the reply n8n also added to memory (lossy), 1.1's reply under `data` and 1.3's passing on the chat message (lossy). Export: the version imported at, 1 only while the node keeps `waitUserReply` alone, otherwise 1.2 (whose output matches this node), with a lossy note that a wait is written with no time limit.

Review fixes (2026-12-21): version 1 now imports as `operation` (`sendAndWait` when `waitUserReply` is true or left out, `send` when false) and drops `waitUserReply`, which the editor does not show, so such a node exports at 1.2 (n8n's 1.0 and 1.2 give the same output for a free-text reply and for a node that only sends, per `Chat.node.ts` `onMessage`). A node that waits with no `limitWaitTime` gets a lossy note on `operation` (n8n waited with no end; a wait here ends after 24 hours and the run fails). `options` or `options.memoryConnection` as one expression is carried with a blocking note, the node refuses it on save, and its memory edge is kept on an optional input (`respondToChatUnknownMemoryPort`, mirrored in `ports.ts`); the edge is dropped as unread only when `memoryConnection` is absent or false. 1.1's reply-under-`data` and 1.3's passed-on-message notes are raised after the connections, only for a node whose main output feeds a step, naming the workflow's own chat trigger when it has one. A missing `message` is blocking; a null `autoSaveHighlightedData` is not reported; export notes 1.1 waiting and 1.3 sending (as after an operation changed here).

# Follow-up: the canvas Chat panel (2026-12-21)

The dock's Chat panel answers as the public chat does. Phase A: with `responseNodes`, each Respond to Chat message (a succeeded node run whose response is `{chatMessage}`, by sequence: `sentChatMessages` in `web/src/lib/workflow-editor/chat.ts`, the same rule as `internal/webhook`'s) is its own assistant bubble, live from the `chat.message` event (`execution.event` frame) and then from the record; a failure keeps what was said, a run that sent nothing says so. Phase B: `sendAndWait` suspends in a manual run the editor's chat started (`editorChatRun`: actor kind user, or none with sign-in off, and a trigger item with a `sessionId`; `engine.ExecutionContext.ActorKind` carries it); key and embed runs, retries and sub-workflows are still refused (embed runs that name an actor may wait since 2026-12-22, FEAT-e4rw8n). `POST /executions/{id}/chat-reply` (`internal/api/handlers/execution_chat_reply.go`) resumes it: same caller kind, same session, chat wait of that run, unconsumed and unexpired, `ResumeItems` compare-and-set (409 on a race), reply item from `webhook.ChatReplyOutput`; refused to embed sessions and scoped keys at the scope gate. `GET /executions/{id}` carries `waitingChatMessage`. The host stops following a run at a chat wait; the session's next message answers it, Reset session cancels it. Tests: node guard, handler auth/tenant/state/race, scope gate, vitest for the session, e2e (`canvas-chat-dock.spec.ts`) for a send-only bubble and ask, answer, continue.
