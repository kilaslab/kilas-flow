---
id: FEAT-odcb5w
title: Import and export the Chat Trigger's n8n settings
status: done
priority: medium
labels:
    - chat
    - interop
    - n8n
parent: EPIC-tbt30a
created: "2026-12-21T18:10:00Z"
updated: "2026-12-21T21:15:00Z"
---
# Description

PR #358 made `kilasflow.chatTrigger` a public chat with n8n's parameter keys and values, but the n8n importer still dropped every chat setting with an "editor-only" reason, so an imported public chat arrived private, and export wrote `public: false`.

# Acceptance criteria

1. Every n8n Chat Trigger version (1, 1.1, 1.2, 1.3, 1.4, 1.5) imports with its chat settings: `public`, `mode`, `authentication`, `initialMessages` and the options n8n has, with n8n's per-version defaults written where the export left them out (response mode streaming for a Chat Hub chat at every version, the last node otherwise).
2. `n8nUserAuth` imports as `kilasflowUserAuth`, with notes for who it admits, `requireExecuteAccess`, `trustedSource` and `includeUserInOutput` (a signed-in member is on the item as `user {id, email}`, with no first or last name; an embed session's message carries no user). A public chat's basic auth keeps its mode and its `httpBasicAuth` credential is re-bound through the usual credential issue, or blocks when none is named; so does a chat whose `public` or `authentication` is an expression. A private chat's leftover authentication is not carried, and its `httpBasicAuth` credential is left behind with a note.
3. An `ai_memory` edge into the trigger is kept when the chat is public, or `public` is an expression, and loads earlier messages from memory, and when the options are one expression (an input that requires no memory); otherwise it is reported as dropped (n8n gives the trigger no Memory input there either), and a private chat's `loadPreviousSession: memory` is not carried.
4. Notes name what is not carried: n8n Chat Hub's fields, `options.autoSaveHighlightedData`, the top-level `binaryPropertyName`, unknown options, and hosted texts left at n8n's default wording (the default greeting is written for a hosted chat that is or may be public). `options.binaryPropertyName` is reported as lossy: files are named `data0`, `data1`, … here, and an expression there is not printed as written. `responseNodes` is kept and reported as blocking (the activation validator refuses it until Respond to Chat exists); expressions in chat settings, options that are one expression, and values the chat does not accept are kept and reported as blocking.
5. Respond to Chat (`@n8n/n8n-nodes-langchain.chat`) imports as the placeholder with a replacement suggestion. One switch, `respondToChatImports` in `internal/interop/n8n/chat_trigger.go`, and the replacements entry go when its mapping lands.
6. Export writes the settings back under n8n's keys, `kilasflowUserAuth` as `n8nUserAuth` with `includeUserInOutput: true`, at the source version, or for a chat written here at the oldest version with its response mode (1.2 public streaming, 1.3 private streaming or `responseNodes`). A private chat is written without what n8n's private chat lacks (authentication, the hosted page's options, `allowedOrigins`, `loadPreviousSession`, a Respond to Webhook answer and a memory connected to the trigger), each named; its `lastNode` response mode, n8n's private default, is not written. A chat whose `public` is an expression is written as one that may be public, with everything. Import → export → import is equal.

# Resolution

Done in `internal/interop/n8n/chat_trigger.go` with table-driven tests in `chat_trigger_import_test.go`; docs in the Chat Trigger page and the n8n migration guide.

The template coverage corpus could not be re-measured from the sandbox (api.n8n.io refused by the proxy). The committed baseline (2026-12-15, 500 templates) has no chat-trigger blocker row, since the chat trigger only ever produced dropped notes; the change can add blocking issues only for `responseNodes` (whose Respond to Chat nodes already block), expression-valued chat settings or options, values the chat does not accept, and a public basic-auth chat that names no `httpBasicAuth` credential. Re-run `make templates-baseline` where the API is reachable.

The chat's activation check refuses basic auth without a credential only for a public chat (`nodes/chat.go`), since the editor hides a private chat's authentication. In the editor, options that are one expression show as unreadable with a Clear button (`web/src/lib/workflow-editor/collection.ts`).

# Follow-up: Respond to Chat imports (2026-12-21)

Criteria 4 and 5 changed when the Respond to Chat mapping landed (`internal/interop/n8n/respond_to_chat.go`): `respondToChatImports` is true, so `responseNodes` imports with no blocking note, and the `@n8n/n8n-nodes-langchain.chat` replacements entry is gone. The tool form (`chatTool`) keeps its typeless entry, having no counterpart. `TestChatTriggerImportKeepsResponseNodesWithItsRespondToChatNodes` (renamed from `TestChatTriggerImportKeepsResponseNodesAndReportsIt`) asserts no blocking issue, the node imported as `kilasflow.respondToChat`, and a workflow that compiles. Template baseline still not re-measured (api.n8n.io refused): the one committed template whose only blocker is `@n8n/n8n-nodes-langchain.chat` should move when `make templates-baseline` runs where the API is reachable.
