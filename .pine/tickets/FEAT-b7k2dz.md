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
- **What bounds it is `execution.max_queued_per_tenant`.** Two workflows that keep queueing each other, or one that queues a run for each of a million items, fill the tenant's queue and then the node fails. A schedule may not be refused there because nothing would try again; this caller can see the error and retry.
- **A queued run is named after its call** (caller, node, pass, item, input), so a node that runs again after a crash or by Retry on Fail does not queue twice.
- **A retry of a background run is a background run**, not a manual one: pinned nodes run.
- **Who started it is hidden from a caller held to one workflow** (an embed session, a key for one workflow).
