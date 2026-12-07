---
id: FEAT-t58m89
title: Embeddable execution history and inspector
status: todo
priority: high
labels:
    - saas
    - embedding
    - executions
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-09-23T02:07:00Z"
updated: "2026-12-07T07:57:32Z"
---

# Description

The embed shows only the last run of the current session. A host has to build its own execution list and cannot show a past run's trace in the editor.

# Acceptance Criteria
- [ ] `/embed/{workflowId}?execution={id}` opens a read-only trace, owner-checked.
- [ ] `mountExecutions({session})` lists the session workflow's runs with status and trigger filters and cursor paging.
- [ ] Both are branded and localised.

# Implementation Plan

# Notes

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, UI/SDK only. Server authz is already done: embeds may list their own workflow's executions (scope.go:259-269) and read one (scope.go:271-284, `ownsExecution` executions.go:676); `listExecutionsInput` has status/trigger/limit/cursor (executions.go:211-217).
- Missing: `?execution=` handling in web/src/routes/embed/[id]/+page.svelte and `mountExecutions` in the SDK.

# Related Files

# Attachments

## Dogfood 2026-12-07 (EPIC-vyjv20)

Confirmed by use: the embed header has no way to open a past run. After an `order.paid` event started a run in the background, the open editor showed nothing about it. Raised to high and moved to EPIC-vyjv20, phase p1: a workflow that runs on events is blind without this. Check FEAT-35bf3e for where the storyboard shows past runs, and add the frame if none exists.
