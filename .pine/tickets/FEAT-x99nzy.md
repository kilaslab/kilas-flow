---
id: FEAT-x99nzy
title: 'Chat Trigger: drop uploaded files'' base64 copy from the stored execution input'
status: todo
priority: medium
labels:
    - chat
    - webhook
    - security
    - storage
parent: EPIC-tbt30a
created: "2026-12-21T17:55:00Z"
updated: "2026-12-21T17:55:00Z"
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

- [ ] After a chat run with files finishes, the stored execution record (input and every node run) holds no base64 of the uploaded files; a test reads the record back and proves it.
- [ ] A retry of such a run either still reaches the files or says plainly that it does not.
- [ ] The Chat Trigger docs page's retention note is removed or updated.

# Notes

- Done in PR #358: the trigger honours `$chatFiles` only for runs the chat boundary queued (execution mode `webhook`, and retries of those); a run-API or sub-workflow caller that puts the key in its input has it dropped unread, so a caller cannot skip the boundary's type checks to have files stored.
