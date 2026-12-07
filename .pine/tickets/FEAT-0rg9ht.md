---
id: FEAT-0rg9ht
title: 'Vertical slice: one MitraChat organisation builds and runs a workflow in the embedded editor'
status: todo
priority: critical
labels:
    - embedding
    - saas
    - mitrachat
deps:
    - FEAT-na9vdc
    - FEAT-35y02d
    - FEAT-bn7d0y
    - BUG-mhqdqs
    - FEAT-7qyqv4
parent: EPIC-g2xm4b
phase: p1
created: "2026-12-06T16:14:21Z"
updated: "2026-12-07T07:57:34Z"
---

# Description

The first real proof: one MitraChat organisation, behind a MitraChat feature flag, opens the embedded KilasFlow editor, builds a workflow from the MitraChat pack, and the workflow runs on a real inbound message.

Keep the slice thin. The purpose is to find integration problems, not to deliver the complete automation product.

# Acceptance Criteria

- [ ] The MitraChat backend mints an embed session with `@kilaslab/flow-sdk` from npm, with actor identity and confinement.
- [ ] A user of the pilot organisation builds "inbound message, then send reply" in the embedded editor and activates it.
- [ ] A real inbound message starts the workflow, and the reply arrives on the channel.
- [ ] The user can see the result of the run.
- [ ] A user of a second organisation cannot see or run the workflow.
- [ ] Each problem found has a ticket under EPIC-g2xm4b, with a priority.

# Note 2026-12-07 (after the dogfood, EPIC-vyjv20)

The dogfood ran the chain with a stand-in host, so the slice is no longer the first search for problems. It is the proof with the real MitraChat. Two dependencies were added because the slice fails without them: BUG-mhqdqs (the channel picker of "Send message") and FEAT-7qyqv4 (a saved edit that does not run). The MitraChat-side tickets are in MitraChat `EPIC-r9sdq1`, phase p1.
