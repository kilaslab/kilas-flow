---
id: FEAT-x99nzy
title: 'Chat Trigger: drop uploaded files'' base64 copy from the stored execution input'
status: done
priority: medium
labels:
    - chat
    - webhook
    - security
    - storage
parent: EPIC-tbt30a
created: "2026-12-21T17:55:00Z"
updated: "2026-12-22T05:45:00Z"
---
# Description

A public chat message with files travels from the webhook boundary to its run as base64 under the reserved trigger-item key `$chatFiles`, because a binary belongs to an execution and the execution does not exist until the message is queued. The Chat Trigger's executor stores each file in binary storage and replaces the list with `data0…` binaries and a `files` summary, so the workflow and every node run see only references.

The execution's own `input` column still holds the queued payload, base64 and all, for as long as the execution is retained. The copy is bounded by the webhook body limit (1 MiB by default), as a multipart webhook's decoded body already is, but it means:

- deleting the stored binaries (binary retention, or a user deleting files) does not delete the file contents: they stay in the execution input until the execution is pruned;
- the execution input is served by the executions API to anyone who can read the execution, so a file a visitor uploaded is readable there as base64, not only through the binary download and its own access checks;
- execution storage carries every upload twice.

Found in the review of PR #358 (FEAT-7patfk). Left as is there because each fix needs a change in the execution store or the queue path, outside the chat boundary.

# Options

1. **Replace the stored input once the trigger has stored the files.** A repository method (`ReplaceInput(ctx, tenant, executionID, input)`, in the Postgres and SQLite execution stores and the in-memory one) called by the runner after the trigger node succeeds, when the trigger's output differs from its input only by the reserved key. Keeps the boundary as it is. Needs care for a run that is recovered by another worker before the replace lands (the trigger then runs again with the original input, which is still correct) and for retries (a retry copies `input`; after the replace it would carry no files, so a retry of a chat run with files must either keep the binaries' references or be documented as not re-sending files).
2. **Store the files at the boundary under a pending scope.** Mint the execution ID first (or store under a pending key), put the files in binary storage before queueing, and queue a payload that carries references only. Removes the base64 from the queue entirely, but binary storage is reached from the API process, a pending scope needs its own garbage collection for messages whose queueing then fails, and a split api/worker deployment must share the store (it already must for Respond to Webhook file answers).
3. **Redact on read.** Strip `$chatFiles` from `input` wherever an execution is served. Smallest change, but the bytes stay at rest and every reader of the column has to remember to do it.

Option 2 is the cleanest end state; option 1 is the smallest change that removes the copy at rest.

# Acceptance Criteria

- [x] After a chat run with files finishes, the stored execution record (input and every node run) holds no base64 of the uploaded files; a test reads the record back and proves it.
- [x] A retry of such a run either still reaches the files or says plainly that it does not.
- [x] The Chat Trigger docs page's retention note is removed or updated.

# Notes

- Done in PR #358: the trigger honours `$chatFiles` only for runs the chat boundary queued (execution mode `webhook`, and retries of those); a run-API or sub-workflow caller that puts the key in its input has it dropped unread, so a caller cannot skip the boundary's type checks to have files stored.

# Outcome (2026-12-22)

Option 2, without a pending scope: the server mints the execution's ID, stores the files under it, and then queues the execution with that ID (`internal/chatfiles`, `Service.QueueWebhookFiles`, `QueueTriggeredAs`). Option 1 was not taken because the base64 would still be at rest, and served, while a run is queued, waiting for a worker, cancelled in the queue or failed before its trigger, and because replacing the input races a recovery by another worker. Nothing has to be replaced now, and the trigger writes nothing, so a run started over uses the same files. No migration.

- **Files without a run.** A mark in `<binary.root>/.held` is written before the first file and removed once the run is queued. A refusal the store is certain of deletes the files at once. A crash, or an error that may have come after the commit, leaves the mark; a sweep on every process settles marks older than an hour by asking whether the execution exists.
- **Retry.** `POST /executions/{id}/retry` copies the files under the new execution. If they are gone it answers `409` and queues nothing.
- **Older rows.** Inputs that hold base64 still run and still retry (the retry holds none), and `Strip` keeps the copy out of the executions API and the KilasFlow node. The rows themselves keep it until pruned: rewriting them would mean scanning every execution's input, for a feature no release has shipped.
- **Split roles.** `binary.root` must now be shared for chats with uploads. It already had to be for downloads and file answers.

Evidence: `internal/webhook/chat_files_record_test.go` reads every row of every table on SQLite and PostgreSQL and finds neither the contents nor their base64 while a run is queued, waiting, resumed, cancelled in the queue, taken over by another worker, finished and retried. There is no in-memory execution store in this repository to test. On the built binary with SQLite, the database file and its WAL held no trace of an uploaded file, and its bytes were gone from `binary.root` once the execution was deleted.

# Follow-up (2026-12-22)

`binary.root` must not be shared between installations with different databases: the sweep would take the other's marks for orphans. This is documented (Deploy for SaaS, Chat Trigger, the setting itself) and not enforced. No identity of a database is stored today, one would need a migration, and a staging copy restored from production would carry the same identity, which is the likeliest way to share the directory by mistake.
