---
id: FEAT-m7qk3w
title: "Respond to Chat: a limit on the wait, after which the run goes on"
status: done
priority: medium
labels:
    - chat
    - engine
    - interop
    - n8n-parity
parent: EPIC-tbt30a
created: "2026-12-22T04:45:00Z"
updated: "2026-12-22T04:45:00Z"
---
# Description

A Respond to Chat node set to `sendAndWait` always waited 24 hours, then failed the run (`wait.expired`). n8n has `options.limitWaitTime` on the node (`values`: `limitType` `afterTimeInterval` or `atSpecifiedTime`, `resumeAmount`, `resumeUnit`, `maxDateAndTime`): at the limit the run goes on with the node's items. The importer dropped it with a lossy note.

# Acceptance Criteria

- [x] `options.limitWaitTime` has the wire shape of the Gmail and Telegram send and waits, is read by the same code (`sendAndWaitDeadline` in `nodes/send_and_wait.go`), and takes expressions in any part.
- [x] At the limit the run goes on with the items the node was given. No limit is unchanged: 24 hours, then a named failure.
- [x] 7 days (`engine.MaxWaitTTL`) is accepted; longer, an interval of 0 or less, a bad unit, type, date or shape is refused by validation when written out, and by the node before it says or stores anything when it comes from an expression. A time already past fails the node before it asks.
- [x] A reply and the limit take the wait once: the reply just before the deadline wins, one from the deadline on is refused, and a race continues the run once (SQLite and PostgreSQL).
- [x] The deadline is durable: another worker, or the server after a restart, settles it.
- [x] After the limit the session's next message starts a new run at once, even while the old run is still at work, on the public chat (the hosted page and the widget post to the same endpoint). The canvas panel stops asking at the limit and its next message starts a new run; `POST /executions/{id}/chat-reply` answers 409.
- [x] The editor edits the setting with the generic collection controls.
- [x] n8n import carries it (a longer interval is set to 7 days and reported) and export writes it back; the round trip is equal.
- [x] Docs (Chat Trigger, execution model, migration guide), changelog, node catalogue and API reference.

# Resolution

The wait keeps its `chat` mode, so only the chat answers it and the resume URL still refuses it. `SuspendError.ContinueAtLimit` is kept in the checkpoint, and `SweepWaits` re-queues such a wait with the node's input as a timer wait's. No migration: a checkpoint without the flag reads as before.

`Service.ChatWaitTimedOut` says whether a run's last chat question ended at its limit (consumed at or after its deadline, which only the sweep does). The public chat asks it before refusing a message as "still being answered".

The editor had no control for a fixedCollection with one group of fields (the Gmail and Telegram options are one JSON box, so nothing rendered there either): `property-field.svelte` now draws the group's fields, for any node. It also applies to Notion's Search filter.

Evidence (2026-12-22): `internal/engine/chat_wait_limit_test.go` on SQLite and PostgreSQL 16; `TestRespondToChatLimitsItsWait` and `TestRespondToChatValidation` in `nodes`; `TestRespondToChatStartsAnewOnceTheQuestionsLimitPassed` in `internal/webhook`; the import, round-trip and export tests in `internal/interop/n8n`; `chat-session.test.ts`, `fixed-collection.test.ts` and `property-field.test.ts`. Each was seen to fail with its source hunk taken out. A real binary on SQLite and on PostgreSQL, with a 4 second limit and curl on the public chat: the question, the run gone on at the limit, a late message starting a second run while the first was still at work, a reply in time resuming, and a limit that passed while the server was killed settled after the restart.

# Known limits

- What a run says after the limit is not shown to the visitor: no answer is open to stream it. If the run then asks again and waits, the session's next message answers that question though the visitor never saw it.
- A time with no offset is read as UTC, as every send and wait here reads it, where n8n reads the workflow's timezone; the import reports it.
- During a rolling upgrade a worker from before this change that settles the deadline fails the run by name, as it did.
- The Playwright spec (`canvas-chat-dock.spec.ts`) was written without a browser to run it in; CI runs it.

# Follow-up (2026-12-22): the session outlasts a long question

A chat finds its waiting run by the session's delivery claim, kept 25 hours from the last message; only the visitor's open stream stretched it over a longer limit, so a reply on day two of a question asked after the visitor left started a new run. `SuspendExecution` now lengthens the claims that name the run (own tenant only, never shortened) to the wait's end plus an hour, in the suspension's transaction, so it needs no stream and works from a worker process. A run that pauses before the chat has pointed the claim at it is covered by the stream's end, which looks once more. A run that works for more than an hour after a limit before it asks again may find the claim pruned; the next message then starts a new run. Tests: `TestChatWaitLongerThanTheSessionKeepsItsClaim` (both questions, SQLite and PostgreSQL), `TestSuspendKeepsTheClaimsThatNameTheExecution`, `TestRespondToChatKeepsTheSessionForALongWaitOfAVisitorWhoLeft`.

The import now judges a limit at a written time on the day of the import: past, more than 7 days away and unreadable dates are each reported as what the node does with them (an unreadable one used to be reported as one with no offset). `importClock` is fixed in the package's tests.
