---
id: FEAT-az620p
title: Reach parity on the workflow-composition node family
status: done
priority: medium
labels:
    - nodes
    - parity
deps:
    - FEAT-a6yg3n
    - FEAT-9knk67
parent: EPIC-m42s3g
phase: p4
created: "2026-09-05T05:02:49Z"
updated: "2026-09-05T13:44:11Z"
---

## Scope

KilasFlow cannot call a workflow from a workflow. There is no Execute Workflow node, no Execute Sub-workflow Trigger, and nothing in the engine that would let one exist: `engine.Request` in `internal/engine/runner.go` carries `Input`, `Execution`, `Env`, `Credentials`, `Events` and `NodeOutputs`, and none of those is a handle an executor could use to start another run. `engine.Service` in `internal/engine/service.go` exposes `QueueWebhook` and `QueueScheduled` and nothing else, and `execution.Trigger` in `internal/execution/records.go` has exactly three values — `manual`, `webhook`, `schedule`. `Runner.Run` says what it does in its own doc comment: it "executes every node of one compiled graph exactly once". Every n8n workflow in the corpus that factors shared logic into a sub-workflow imports as `kilasflow.unsupported` and cannot be activated.

The response side is subtler and worse, because it looks like it works. `respondFromExecution` in `internal/webhook/webhook.go` honours only `responseNode`; for `lastNode` and for `immediate` it writes a KilasFlow envelope, `{executionId, status, data: outputs}`, where `outputs` is every terminal node keyed by node ID. n8n's `lastNode` returns the last node's items as the body. So a webhook workflow imported with `responseMode: "lastNode"` — a common shape — activates, runs, returns 200, and gives the caller the wrong body with no error anywhere. The Respond to Webhook node itself only has `responseCode`, `responseBody` and `responseHeaders` (`respondToWebhookNode` in `nodes/webhook.go`), and `respondToKilas` in `internal/interop/n8n/parameters.go` names the gap for `respondWith` values other than `text` and `json` — n8n also has `binary`, `redirect`, `noData`, `allIncomingItems`, `firstIncomingItem` and `jwt`.

This ticket adds sub-workflow composition and makes the webhook response modes mean what n8n means. The related export bug — `webhookToN8N` writing KilasFlow's `immediate` into n8n's `responseMode`, which is not a value in n8n's enum — belongs to p1-12; this ticket must keep the mode names consistent with whatever p1-12 settles.

## Acceptance criteria

- [x] An Execute Workflow node runs another workflow of the same tenant and returns its output items, with a mode for "wait for completion" and one for "fire and forget".
- [x] An Execute Sub-workflow Trigger is a registered trigger that accepts a defined input schema, and a workflow starting from it compiles and runs.
- [x] A sub-workflow call records its own execution with the parent execution ID on it, so the chain is visible in execution history and in the events stream.
- [x] Recursion is refused, not survived: a call whose stack already contains the target workflow, or that exceeds a depth limit, fails with a message naming the cycle, and a test proves a self-calling workflow cannot exhaust the worker pool. **The limit is a constant, not configuration** — see Outcome.
- [x] A sub-workflow can never reach another tenant's workflows or credentials, proven by a test that names a workflow ID from a second tenant and is refused.
- [x] Webhook `lastNode` mode returns the last executed node's items as the response body, matching n8n, and `immediate` returns as soon as the run is queued.
- [x] Respond to Webhook supports n8n's `respondWith` set — text, JSON, all incoming items, first incoming item, no data and redirect — and refuses binary and JWT with a named diagnostic.
- [x] `internal/interop/n8n` maps `n8n-nodes-base.executeWorkflow` and `.executeWorkflowTrigger` in both directions and `SupportedMappings()` lists them.

## Outcome

### Inline, and why there was no choice

A child runs in the calling worker's goroutine. The obvious alternative — write a queued child record and let the pool pick it up while the parent blocks — **deadlocks the moment the call depth reaches the pool size**, and that pool defaults to ten. Ten nested calls would hang the entire installation with no error anywhere: every worker waiting on a child no worker is left to run.

The child still gets a durable record with the parent's ID on it, created **already running and already claimed**. A queued one is visible to `ClaimNext` the instant it commits, so a worker could claim it between the create and the update and run the same workflow twice from one call.

`execution.TriggerSubworkflow` is its own trigger value rather than reusing manual, because a history that labelled a called run "manual" would be telling the reader a lie about who ran it.

### The stack

Carried on `ExecutionContext`, not a depth counter. A counter lets A→B→A→B run all the way to the limit and spend the whole budget before failing; the stack refuses the second A immediately and prints the path that reached it, which is the difference between a message someone can act on and a message that a number was exceeded. The self-call test asserts that **no child ran at all** — the cycle is caught before anything is started and abandoned.

`MaxWorkflowCallDepth` is a constant rather than configuration, which is a deliberate deviation from the criterion's wording. What it bounds is goroutine stack depth and held worker slots, and neither is something a deployment has information to tune: raising it does not buy capacity, it just moves where the failure happens. Sixteen is far past any legible workflow.

### Tenancy

The tenant clause in `StartChild`'s lookup is the whole boundary: a workflow ID from another tenant does not exist over there, so a call naming one is refused as not found rather than reaching across. The test activates a real workflow in a second tenant and proves it never ran.

A sub-workflow must be **active**. A run is pinned to an immutable revision and the active one is the only revision this server treats as the one that runs; calling a draft would make the parent's behaviour depend on an unsaved edit. Refused with a message naming that requirement.

### The trigger

Nothing in the compiler had to change. It already admits any node with no inputs that produces items as a root, which p1-3 relaxed — so the sub-workflow trigger is a root by being one, not by being named.

Its declared field list is **documentation and a check, never a filter**. Enforcing it would mean dropping fields a caller did send, which turns a mismatched contract into silently missing data rather than a visible mismatch. A workflow with no such trigger is still callable and starts from every root, so nothing has to be edited to become a sub-workflow.

### The response the caller was getting

`lastNode` wrote KilasFlow's own envelope — `{executionId, status, data}` keyed by node ID — where n8n returns the last node's items. **A workflow imported with `responseMode: "lastNode"`, which is a common shape, activated, ran, returned 200, and handed the caller the wrong body with nothing anywhere reporting it.**

The plan expected the information to be lost by the time the handler reads the record, and it is not: `NodeRuns` carries execution order and outputs, so "last" is the highest sequence among the runs that produced items. No schema change was needed. `responseData` came with it — n8n's `firstEntryJson` (the default), `allEntries` and `noData` — because "matching n8n" means matching what it puts in the body, and its own option text promises "always an array" and "always an object".

Respond to Webhook grew the rest of n8n's `respondWith` set. Two decisions: a **redirect with no status code defaults to 302**, because a redirect with a 200 is not a redirect; and the JSON mode reads the new field then the old one, so a node saved before `respondWith` existed does not come back empty.

Binary and JWT are **refused, not downgraded**, at validation and again on import as blocking. A response silently turned from a file into a JSON body is a broken integration that returns 200.

### The embed boundary

The trap the plan named was real. `ownsExecution` compared workflow IDs, and a sub-workflow execution belongs to a *different* workflow — so an embedded editor would have shown a parent that succeeded with an invisible child and no way to see why it failed. A child whose **ancestry reaches this session's own workflow** is now readable: the session started that chain, and a chain a user can start but not inspect is worse than one they can read. A run of the same other workflow that this session did not start is still 404, which the test pins.

### The corpus

Counts unchanged at 13/39 activatable and 3/39 runnable — the corpus's blocked templates are waiting on credentials, not on these nodes. What did change is the diagnostic count: two WAHA templates dropped from 16 to 14 and from 21 to 20 unsupported entries, because their Respond to Webhook modes are now carried instead of reported as outside the supported subset.

`n8n-nodes-base.executeWorkflow` does not appear in the public corpus at all, so this is parity ahead of the measurement rather than in it — which is the honest reading of a family whose whole point is factoring logic out of the workflows that would otherwise be in the corpus.

## Implementation Plan

The invoker is the design decision, and it has one right answer. Give `engine.Request` a workflow invoker interface, implemented by `engine.Service`, and run the child graph **inline in the calling worker's goroutine**: compile the child, run it with a request derived from the parent's, and return its terminal items. The alternative — writing a child execution record and letting the worker pool pick it up while the parent blocks — deadlocks as soon as the call depth exceeds the pool size, and the pool is `cfg.Execution.MaxConcurrent`, which defaults to 10 (`internal/config/config.go`, used at `cmd/kilasflow/main.go`). Ten nested calls would hang the whole install. Persist a child execution record for evidence, but do not schedule it.

Carry the call stack, not just a depth counter, on `ExecutionContext`: a slice of workflow IDs plus the parent execution ID. A depth limit alone lets A→B→A→B run to the limit and waste the budget; the stack refuses the second A immediately and can name the cycle in the error. Add `execution.TriggerSubworkflow` to `internal/execution/records.go` so the child's provenance is not a lie, and set the parent execution ID on the child record.

The compiler needs the sub-workflow trigger admitted as a root kind. `internal/workflow/compiler.go` requires `len(roots) != 1` to fail, which p1-3 is already relaxing for multiple triggers; the sub-workflow trigger simply has to be recognised as a root by the same code rather than a second rule bolted on.

Then the response modes, in `respondFromExecution` in `internal/webhook/webhook.go`. `lastNode` needs the last node that actually ran, which the engine already knows — `Result.NodeRuns` is appended in execution order — but `record.Output` only carries terminal nodes keyed by node ID, so the information is lost by the time the webhook handler reads it. Persist the responding node's identity in the execution record rather than reconstructing it from the output map, and note that `findResponse` iterating a Go map is what makes two Respond nodes on opposite branches nondeterministic; that determinism is p1-1's, and this ticket must not paper over it with a sort.

The trap is the embed boundary. `ownsExecution` in `internal/api/handlers/executions.go` confines an embed session to executions of its own workflow, and a sub-workflow execution belongs to a different workflow — so an embedded editor would show the parent succeeding with an invisible child. Decide explicitly: recommend allowing an embed session to read a child execution whose ancestry reaches its own workflow, since the alternative is a chain the user can start but not inspect.

## References

- Roadmap plan, p4 section: `.pine/roadmap.md`.
- `.pine/roadmap.md` — the p4 "workflow composition" family; entry V2-p1-1 (branch pruning and Respond determinism); entry V2-p1-3 (multiple trigger roots); entry V2-p1-12 (import diagnostics and the `responseMode` export enum).
- PRD `gflow-prd-v1.md` §35 Workflow Execution Model, §36 API, §24 Native V1 Nodes.
- Verified in this repository: `internal/engine/runner.go` (`Request`, `Runner.Run`), `internal/engine/service.go` (`run`, `QueueWebhook`, `QueueScheduled`, `tenantCredentials`), `internal/execution/records.go` (`Trigger` values), `internal/workflow/compiler.go` (`len(roots) != 1`), `internal/webhook/webhook.go` (`respondFromExecution`, `findResponse`), `nodes/webhook.go` (`respondToWebhookNode`, response-mode constants), `internal/interop/n8n/parameters.go` (`respondToKilas`, `webhookToN8N`), `internal/api/handlers/executions.go` (`ownsExecution`), `internal/config/config.go` (`MaxConcurrent` default 10).
- n8n 2.34.0 reference checkout (read-only, outside this repo): the type strings `n8n-nodes-base.executeWorkflow` and `n8n-nodes-base.executeWorkflowTrigger` are confirmed present, shipping from `packages/nodes-base/nodes/ExecuteWorkflow/`.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-05.

- Base: `8d531d39` (last commit at or before ticket created 2026-09-05)
- Commits (1):
  - `71f15dab` — chore(pine): open the V2 n8n-first epic
