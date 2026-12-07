---
id: FEAT-c8j95c
title: 'Workflow list for host pages: trigger summary and last execution'
status: todo
priority: medium
labels:
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p2
created: "2026-12-07T05:18:57Z"
updated: "2026-12-07T07:57:33Z"
---

# Problem

A host builds its own workflow list page with the tenant key (saas-playbook step 4). `GET /api/v1/workflows` returns only `id`, `name`, `active`, `latestRevision`, `tags` and `updatedAt`. The MitraChat list (FEAT-35bf3e, W1) shows the trigger of each workflow and the status and time of the last run. The host must call the contract route and the executions route one time for each workflow.

The same list is the source of "workflows that an agent can use as a tool" (FEAT-ghaexv): the host needs the trigger kind and the declared inputs without one call for each workflow.

# Acceptance Criteria

- [ ] The list item carries a trigger summary: the entry node types of the revision that a call runs.
- [ ] The list item carries the last execution: id, status, start time.
- [ ] The list can be filtered by trigger node type.
- [ ] The cost stays bounded: one query for the page, not one for each row. A test covers a page of 100 workflows.
- [ ] The SDK types and the API reference are generated again.

# Related Files
- internal/api/handlers/
- sdk/src/server.ts
