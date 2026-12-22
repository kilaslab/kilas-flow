---
id: FEAT-b7k2dz
title: 'Start a sub-workflow in the background'
status: done
priority: high
labels:
    - engine
    - nodes
created: "2026-12-22T17:30:00Z"
updated: "2026-12-22T18:00:00Z"
---

# Description

Found while testing KilasFlow as a backend: there was no way to hand work to the
queue. "Fire and forget" waited for the called workflow and failed when it failed,
so an endpoint that sent a mail kept its caller waiting, and an n8n workflow with
*Wait For Sub-Workflow Completion* off did not do what it does in n8n.

# Acceptance Criteria
- [x] Execute Sub-workflow can queue the called workflow as a run of its own and go on at once, once for all items or once for each.
- [x] The run names the run and workflow that started it, on its page and in the API.
- [x] It counts toward the tenant's concurrent runs, may wait, and keeps the test mark.
- [x] A workflow that queues itself, an inactive one and another tenant's are refused.
- [x] n8n's `waitForSubWorkflow: false` maps to it both ways.

# Decisions
- **"Fire and forget" keeps its behaviour under a clearer label**, so no existing workflow changes.
- **The run has no parent execution.** A parent marks a run that holds no worker of its own, which the tenant limits do not count and which may not wait. Who started it is recorded as the run's actor instead.
- **Two workflows that keep queueing each other are not refused**, as two that call each other over HTTP are not. The tenant's limits hold them, and deactivating either stops them.
