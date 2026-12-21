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
updated: "2026-12-21T19:00:00Z"
---
# Description

PR #358 made `kilasflow.chatTrigger` a public chat with n8n's parameter keys and values, but the n8n importer still dropped every chat setting with an "editor-only" reason, so an imported public chat arrived private, and export wrote `public: false`.

# Acceptance criteria

1. Every n8n Chat Trigger version (1, 1.1, 1.2, 1.3, 1.4, 1.5) imports with its chat settings: `public`, `mode`, `authentication`, `initialMessages` and the options n8n has, with n8n's per-version defaults written where the export left them out (response mode streaming for a Chat Hub chat at every version, the last node otherwise).
2. `n8nUserAuth` imports as `kilasflowUserAuth`, with notes for who it admits, `requireExecuteAccess`, `trustedSource` and `includeUserInOutput` (the user is always on the item here). Basic auth keeps its mode and its `httpBasicAuth` credential is re-bound through the usual credential issue.
3. An `ai_memory` edge into the trigger is kept when the chat is public and loads earlier messages from memory; otherwise it is reported as dropped (n8n gives the trigger no Memory input there either), and a private chat's `loadPreviousSession: memory` is not carried.
4. Notes name what is not carried: n8n Chat Hub's fields, `options.autoSaveHighlightedData`, `binaryPropertyName`, unknown options, and hosted texts left at n8n's default wording. `responseNodes` is kept and reported as blocking (the activation validator refuses it until Respond to Chat exists); expressions in chat settings are kept and reported as blocking.
5. Respond to Chat (`@n8n/n8n-nodes-langchain.chat`) imports as the placeholder with a replacement suggestion. One switch, `respondToChatImports` in `internal/interop/n8n/chat_trigger.go`, and the replacements entry go when its mapping lands.
6. Export writes the settings back under n8n's keys, `kilasflowUserAuth` as `n8nUserAuth` with `includeUserInOutput: true`, at the source version, or for a chat written here at the oldest version with its response mode (1.2 public streaming, 1.3 private streaming or `responseNodes`). Import → export → import is equal.

# Resolution

Done in `internal/interop/n8n/chat_trigger.go` with table-driven tests in `chat_trigger_import_test.go`; docs in the Chat Trigger page and the n8n migration guide.

The template coverage corpus could not be re-measured from the sandbox (api.n8n.io refused by the proxy). The committed baseline (2026-12-15, 500 templates) has no chat-trigger blocker row, since the chat trigger only ever produced dropped notes; the change can only add blocking issues for `responseNodes` (whose Respond to Chat nodes already block) and expression-valued chat settings. Re-run `make templates-baseline` where the API is reachable.
