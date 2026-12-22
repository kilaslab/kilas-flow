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
- **A repeat reads the run** instead of replaying a stored answer: the answer may be a customer's data and would outlive `execution.retention`, and it gives a host a way to follow a call that was `running`.
- **Once a run exists, no error**: a caller that cannot learn the outcome is told `running` with the execution id. An error would invite a second run.
- **The trigger's own output is never the answer**: it is what the caller sent.
