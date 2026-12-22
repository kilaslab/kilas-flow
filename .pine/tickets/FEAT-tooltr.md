---
id: FEAT-tooltr
title: 'Tool Trigger: a workflow as a tool of the host''s own AI agent'
status: done
priority: high
labels:
    - embedding
    - api
    - nodes
created: "2026-12-22T13:50:00Z"
updated: "2026-12-22T14:20:00Z"
---

# Description

A product that embeds KilasFlow often has an AI agent of its own, and wants part
of what it does to follow fixed steps. It could start a workflow (host events,
`run`) but had no way to learn which workflows its agent may use, what they take,
or to get an answer back in the same turn without a webhook URL per workflow.

# Acceptance Criteria
- [x] A trigger node declares a name, a description and typed inputs; names are unique per tenant, checked at activation.
- [x] One list call and one call by name, with the tenant key or an unbound scoped key; embed sessions refused.
- [x] Input is checked before a run is queued; the host's context is kept apart from it.
- [x] An idempotency key never runs the workflow twice, and never stores the answer.
- [x] Works when the run is on another process (answer read from the stored run) and when the caller goes away.
- [x] SDK, CLI, MCP, docs, e2e.

# Decisions
- **Not a mode of the MCP Server Trigger.** That one publishes the tool nodes attached to it at one workflow's URL, in a protocol. A host holds one tenant key and wants every tool at once, and here the workflow is the tool.
- **Its own table (`tool_bindings`)**, synced in the activation transaction like webhook bindings and host event subscriptions, so listing compiles nothing.
- **The key covers the queueing, not the wait** (review). Held through the wait, a crash or a lease shorter than the timeout let a retry run the workflow again. A repeat waits for the first run, so the answer is never stored with the key and does not outlive `execution.retention`; a run that is gone is a 410.
- **Only a Respond to Webhook node answers** (review). The webhook's fallback, the last node that produced items, is for a workflow that looked something up and then refused it exactly what it refused, and here a model reads it out.
- **A call waits at most 25 seconds** (review): the SDK, the CLI and many gateways give up at 30, and a caller that gave up has not even learned the run's id.
- **Responses are read while the run goes on** (review), through the narrow read the chat uses: with separate API and worker processes that is the only way an early answer arrives early.
