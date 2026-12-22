---
id: FEAT-e4rw8n
title: The embedded editor's chat answers a Respond to Chat question
status: done
priority: medium
labels:
    - chat
    - embed
    - security
parent: EPIC-tbt30a
created: "2026-12-22T05:55:00Z"
updated: "2026-12-22T05:55:00Z"
---
# Description

The canvas Chat panel answers a question a Respond to Chat node asks (FEAT-pla7rg), but not in the embedded editor: the node refused to wait in a run an embed session queued, and `POST /executions/{id}/chat-reply` refused every embed session. Resuming a wait from a host page is the confused-deputy shape `internal/engine/approval.go` warns of, and nothing had yet said whose question it was.

The execution record already says it: `actor_id`, the host user's id signed into the token that queued the run. A reply is taken from a session with the same one.

# Acceptance Criteria

- [x] An embed session with `workflow:run` and an `actor` starts a chat run that waits, and answers it.
- [x] It answers after the host replaced its token with another for the same `actor.id`.
- [x] Refused, with the run untouched: another `actor.id` (403), a session or a run with no actor (403), no `workflow:run` (403), another workflow (404), another tenant (404), an expired token (401), an API key (403), a run a member, a key, the sign-in-off dashboard or the public chat started (409), a retry (409), another chat session (409), an approval, webhook, form or timer wait (409), an expired or answered question (409).
- [x] The reply is held to the replying token's own grant: a credential the run uses and the token does not grant is 403.
- [x] In a run with no actor the node fails before it asks and says that the session names no actor.
- [x] The embedded Chat panel shows the question and sends the answer. The host gets one `execution-started` and one `execution-finished` for the run, `cancelled` when the user resets the chat. A run started by Execute that stops at a question is cancelled, as in the dashboard.
- [x] Embed permit table, OpenAPI, SDK docs, Chat Trigger, tenancy and embedding pages, changelog.

# Resolution

No migration. The gate (`internal/api/middleware/scope.go`) asks for `workflow:run`; the handler (`internal/api/handlers/execution_chat_reply.go`) decides everything that needs the record. The dashboard and the embedded editor now follow a run through one function, `web/src/lib/workflow-editor/follow-run.ts`, so a chat pause behaves the same in both.

A session with no actor is refused rather than matched by its token's id: the record does not keep that id, and it would stop matching at the first token refresh, minutes later. Every user of an embedded workflow can read its runs, `sessionId` included, so the chat session alone proves nothing.

Evidence (2026-12-22): `internal/api/embed_chat_reply_test.go` over the served API and the engine; `internal/api/handlers/execution_chat_reply_test.go`; `internal/api/middleware/embed_permit_test.go`; `nodes/respond_to_chat_test.go`; `web/src/lib/workflow-editor/follow-run.test.ts`.

# Known limits

- `actor.id` is the host's word. Users minted with one shared id are one user here.
- A session with `workflow:run` can still cancel any run of its workflow, another user's waiting chat included, as before.
- A question that ends at its own time limit is not followed further, so the host gets no `execution-finished` for it.
- `embed-chat.spec.ts` was written without a browser to run it in; CI runs it.
- A reply through `chat-reply` spends nothing of the tenant's run allowance, on purpose: no resume does (approval, resume link, form). Each wait is taken once, and the run was counted when it was queued. A public chat's reply spends the webhook allowance, because every message to that endpoint does.
- 2026-12-22: an answer the server refuses because its question's own limit passed no longer posts a false `error {code: run-failed}` to the host before the new run it starts (`web/src/lib/embed/run-failure.ts`, the same test the Chat panel starts over by). `embed-chat.spec.ts` covers it end to end and was written without a browser to run it in; CI runs it.
