---
id: FEAT-t58m89
title: Embeddable execution history and inspector
status: done
priority: medium
labels:
    - saas
    - embedding
    - executions
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-14T16:50:14Z"
---

# Description

The embed shows only the last run of the current session. A host has to build its own execution list and cannot show a past run's trace in the editor.

# Acceptance Criteria
- [x] `/embed/{workflowId}?execution={id}` opens a read-only trace, owner-checked.
- [x] `mountExecutions({session})` lists the session workflow's runs with status and trigger filters and cursor paging.
- [x] Both are branded and localised.

# Implementation Plan

Done on branch `feat/embed-execution-history` (2026-12-14).

- Server: one gap. `?trigger=hostEvent` answered 422 because the list filter did not accept that trigger; `parseExecutionTrigger` now does (test: `TestExecutionAPIFiltersHistoryByEveryRecordedTrigger`, red before the fix). The authz the audit found was enough: a run of another workflow or tenant answers 404 under the embed token.
- Shared trace: the dashboard run page's body (canvas, AI logs, inspector, run selector, node data, console, AI call browser) moved to `execution-trace.svelte`; the dashboard keeps its header, Stop/Retry/Delete and live stream, and renders the same body.
- Embed: `embed-shell.svelte` (handshake, branding, theme, error card) is shared by `/embed/{id}` and the new `/embed/{id}/executions`. `?execution={id}` renders `embed-execution-trace.svelte` instead of the editor: no run controls, a localised not-found card for 404 (posting `error` `not-found`), and a 2 s poll while the run is not finished (EventSource cannot carry the embed token). The run list (`embed-executions.svelte`) filters by status and trigger through the server, pages by cursor, opens a run in the same frame via replaceState and posts `kilasflow:execution-selected` {workflowId, executionId}. Execution ids are validated before reaching the generated client, which does not escape them.
- Protocol stays v2: the new event and frames are additive. The trace and list frames answer every command with `{ ok: false, code: 'unavailable' }` so no host promise waits.
- SDK: `MountOptions.executionId`, `mountExecutions(options)` returning `{ iframe, setSession, unmount }`; both mounts share an internal `mountFrame`. README, CHANGELOG, generated reference, embedding and SDK guides updated.
- Tests: vitest (`executions.test.ts`, commands, execution helpers), sdk `browser.test.ts`, e2e `embed-executions.spec.ts` (3 tests; not run in the authoring sandbox, which has no browser).

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, UI/SDK only. Server authz is already done: embeds may list their own workflow's executions (scope.go:259-269) and read one (scope.go:271-284, `ownsExecution` executions.go:676); `listExecutionsInput` has status/trigger/limit/cursor (executions.go:211-217).
- Missing: `?execution=` handling in web/src/routes/embed/[id]/+page.svelte and `mountExecutions` in the SDK.

# Related Files

- internal/api/handlers/executions.go
- web/src/lib/components/workflow-editor/execution-trace.svelte
- web/src/lib/embed/embed-shell.svelte, embed-execution-trace.svelte, embed-executions.svelte, executions.ts, host-link.svelte.ts
- web/src/routes/embed/[id]/+page.svelte, web/src/routes/embed/[id]/executions/+page.svelte
- sdk/src/browser.ts
- e2e/tests/embed-executions.spec.ts

# Attachments
