---
id: FEAT-hevpck
title: 'Trigger pack for host events only, and the list of types anyone listens for'
status: done
priority: high
labels:
    - embedding
    - api
    - nodes
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T14:55:00Z"
---

# Description

A product that embeds KilasFlow wants its own trigger on the canvas: its name,
its icon, a picker of its events in its users' language. The built-in Host Event
trigger has the picker but not the name, and a pack trigger needed a webhook the
product has no use for and one output per event.

The same product raises events all day whose payload is its customers' data, and
could not know whether anybody listens before sending one.

# Acceptance Criteria
- [x] `trigger.hostEvents` without `trigger.webhook` loads as one output and a required `events` multi-select made from the catalogue.
- [x] Keys that describe a delivery or a port per event are refused beside it, naming the key.
- [x] Packs with a webhook behave as before.
- [x] `GET /api/v1/events/subscriptions` answers the caller's tenant's types only, `[]` when there are none, with the full tenant key only.
- [x] SDK, CLI, MCP, docs.

# Decisions
- **No new block.** The absence of a webhook is the whole difference; a `mode` key would be a second way to say it that could disagree.
- **The picker is required**, unlike the built-in node's: that one has active workflows with nothing picked, a new node type has none.
- **Types, not workflows.** The host needs to know whether to send, and a list of workflows per type would be the workflow list again.
