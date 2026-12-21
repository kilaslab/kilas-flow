---
id: FEAT-7patfk
title: 'Chat Trigger: public chat ingress, hosted page, auth, streaming'
status: done
priority: high
labels:
    - chat
    - webhook
    - security
    - n8n-parity
parent: EPIC-tbt30a
created: "2026-12-21T16:55:02Z"
updated: "2026-12-21T17:55:00Z"
---
# Description

The Chat Trigger (`kilasflow.chatTrigger`) answered only the canvas Chat panel: no address, no hosted page, no way for a widget on another site to reach it, no authentication, no streaming, no earlier messages. n8n's chat trigger does all of that, so a chat moved from n8n arrived as an editor toy and the "chat with your workflow on your own site" story did not exist.

This ticket is the server side: the trigger's parameters, its binding, the chat protocol at the webhook boundary, the hosted page document, authentication, and the memory read behind "show earlier messages". The chat widget that the hosted page loads (`/chat-widget/v1/hosted.js`) is built separately; this ticket only names its address and the configuration JSON it reads.

# Acceptance Criteria
- [x] The trigger takes n8n's parameters, key for key and value for value (`public`, `mode`, `authentication`, `initialMessages`, and the `options` collection), with today's behaviour as every default, labels and descriptions in our own words, and a validator that names an unknown mode, authentication, response mode or history source, a basic-auth chat without its credential, and an expression in a setting read before any run.
- [x] `responseNodes` is refused by name in one place (`validateChatResponseMode`) until Respond to Chat exists.
- [x] A chat binds only while public (`WebhookDeclaration.BindWhen`, honoured by `webhook.Extract`), POST plus a GET handshake on the static label `chat`, and its route survives toggling public and re-activation.
- [x] A memory input (`ai_memory`, at most one, required) appears only while `options.loadPreviousSession` is `memory`, through `PortsFor`, mirrored in the editor's `ports.ts` and pinned by the ports golden; a trigger with only attachment inputs stays a compiler root.
- [x] The chat protocol (`internal/webhook/chat.go`): GET serves the hosted page (404 for an embedded chat), POST takes JSON or, when uploads are on, multipart; sessionId, chatInput, metadata and file limits are enforced with a 400 that says what to fix; files are checked against the allow list by declared and sniffed type and reach the run as `data0…` with a `files` summary.
- [x] `loadPreviousSession`: off answers `{"data":[]}`; from memory reads the wired memory with no run (Simple, Postgres and Redis chat memory, same session key rules, tenant-confined credentials, LangChain serialisation, tool and system turns hidden, newest 200 within 512 KiB); manually runs the workflow.
- [x] Response modes: last node (the last node's first item, as a webhook's lastNode mode; 500 `{"message":"Error in workflow"}` on failure, 504 past the chat timeout), Respond to Webhook node, and streaming (n8n's NDJSON begin/item/end/error/reset chunks, AI Agents only, positional node labels, keep-alive, a run that streamed nothing sends its reply as one item).
- [x] Authentication: none, basic auth (a realm per chat), and `kilasflowUserAuth` (the dashboard session of the chat's own tenant, same-origin only, or an embed token with the run scope for this workflow or a workspace folder holding it); refused POSTs are 401 problems, a refused page view is a 401 page linking to sign-in, an unwired check fails closed; `webhook.require_auth` counts both modes.
- [x] The hosted page keeps its origin under an exact policy (nonce script, inline styles, `connect-src 'self'`, `img-src 'self' data: blob:`, Trusted Types, `frame-ancestors` from the allowed origins and never `*` behind KilasFlow sign-in), with nosniff, no-referrer and no-store, and author text passed as escaped JSON data.
- [x] Body limit 413, queue and rate limits 429, CORS preflight, metrics counted once per request.
- [x] Tests for every mode and refusal above, and `FuzzChatRequest` over JSON and multipart.
- [x] Docs page (concepts/chat-trigger), CHANGELOG entry, generated artefacts current.

# Notes

- Files travel from the boundary to the run base64-encoded under the reserved item key `$chatFiles` and are stored by the trigger's executor: a binary belongs to an execution, which does not exist until the message is queued. The encoded copy stays in the execution's input record, bounded by the webhook body limit; the docs say so, and FEAT-x99nzy tracks removing it. The trigger honours the key only on runs the chat boundary queued (mode `webhook`); any other run has it dropped unread.
- The page's `connect-src` also names `server.public_url`'s origin when it is set, for a page opened at another address than the one it posts to.
- Loading a session manually honours the Respond to Webhook response mode when the chat is set to it, and never streams.
- A session-cookie caller must send no Origin or this instance's own; an embed caller must hold the `run` scope. With dashboard auth disabled no session is admitted, so `kilasflowUserAuth` then admits embed sessions only.
- A visitor's history read runs no DDL: Postgres Chat Memory is read without `CREATE TABLE IF NOT EXISTS` and a missing table (42P01) is an empty conversation; a Redis key of another type (WRONGTYPE) or a list of non-messages is empty too, like a missing key. At most four history reads run at once per workspace (2 s wait, then 503 with Retry-After).
- The session id is the only key to a conversation, also under KilasFlow sign-in (any member who learns another's id can load it); the docs say so and suggest a memory session key that includes `$json.user.id` for private chats.

Review follow-up (PR #358 review):
- The lastNode answer is `lastNodeItems` exactly, as a webhook's lastNode mode (n8n's rule); the canvas Chat panel keeps its "newest item that says something" walk, which the docs point out.
- Only AI Agents stream: `WebhookDeclaration.StreamNodes`, resolved by Extract into `$streamNodes`; no agent streams nothing until the reply.
- 30 messages a minute per (chat, caller network) on every chat POST (`Limits.ChatCallerPerMinute`); the page GET spends none of it.
- Page CSP: `img-src 'self' data: blob:`, `require-trusted-types-for 'script'`, and `frame-ancestors 'self'` plus named origins only for `kilasflowUserAuth`. The chat widget must therefore be Trusted Types clean.
- The generic body decode skips Chat and MCP triggers; `$chatFiles` is honoured only on runs the chat boundary queued (mode `webhook`). The stored input's base64 copy is FEAT-x99nzy.
- The `responseNodes` refusal is lifted by FEAT-pla7rg, which adds the Respond to Chat node and the mode.
- Left for follow-ups: the n8n importer still drops the public chat's settings (`internal/interop/n8n` `chatTriggerToKilas`), and the editor draws a Chat Trigger with its memory input as a hub, as it draws the MCP Server Trigger.
