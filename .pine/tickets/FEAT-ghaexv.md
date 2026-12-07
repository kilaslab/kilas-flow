---
id: FEAT-ghaexv
title: 'Agent-to-workflow path: a MitraChat agent calls a KilasFlow workflow as a tool'
status: todo
priority: high
labels:
    - ai
    - mcp
    - saas
    - mitrachat
deps:
    - FEAT-0rg9ht
parent: EPIC-g2xm4b
phase: p2
created: "2026-12-06T16:14:21Z"
updated: "2026-12-07T07:57:34Z"
---

# Description

Before the retirement, a MitraChat agent called a workflow as a tool. MitraChat now uses HTTP external tools again. Decide and prove how an agent calls a KilasFlow workflow and gets the result in the same turn.

Candidates:
- A webhook trigger that responds with the workflow result, called as an HTTP external tool.
- An MCP Server Trigger (part of FEAT-nq1vsx), because MitraChat has an MCP client.

The old MitraChat path had a 45 s timeout problem: the agent saw a failure while the workflow continued to write data. The new path must define what the agent sees on a timeout.

# Acceptance Criteria

- [ ] One path is selected, with the reason recorded in this ticket.
- [ ] A MitraChat agent calls a KilasFlow workflow and uses the returned data in its reply.
- [ ] The call is scoped to the tenant of the organisation and is authenticated.
- [ ] The behaviour on a timeout is defined and tested: the agent gets a clear result, and the run state is visible.

# Findings 2026-12-06 (read from both repositories, not run)

- The webhook path needs no KilasFlow code. MitraChat external tools call HTTP with `mode: sync`, a `timeout_ms` and an HMAC signature. The KilasFlow webhook node has the response modes `lastNode` and `responseNode` and header authentication.
- The MCP path is not available today. MitraChat connects to MCP servers over HTTP. `kilasflow mcp serve` is stdio only (FEAT-qf0hsa), and the MCP Server Trigger is not built (FEAT-nq1vsx).
- Double reply risk: the MitraChat agent and a workflow can answer the same inbound message. Define one rule, for example with the MitraChat conversation control mode, and add it to the acceptance criteria.
- AI nodes: the KilasFlow agent and model nodes run outside MitraChat AI billing. Decide whether to deny them for each tenant (FEAT-mngmn1) at the start.
