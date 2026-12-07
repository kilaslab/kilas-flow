---
id: FEAT-35y02d
title: 'MitraChat node pack contract: inbound-message trigger and send-message action'
status: todo
priority: high
labels:
    - packs
    - saas
    - mitrachat
parent: EPIC-g2xm4b
phase: p1
created: "2026-12-06T16:14:20Z"
updated: "2026-12-07T07:57:33Z"
---

# Description

MitraChat ships its own node pack for its product actions and domain events. The pack code is in the MitraChat repository. This ticket defines and proves the contract on the KilasFlow side with the smallest useful pack: one trigger and one action.

- Trigger: inbound message, delivered through host event ingestion (FEAT-mccadj) with a trigger filter (FEAT-1ge0xc).
- Action: send message, which calls the MitraChat API with a pack-declared credential (FEAT-n12211) and a channel picker (FEAT-pt6ge9).

The shipped packs `packs/gowa`, `packs/telegram` and `packs/waha` are the reference for the format.

# Acceptance Criteria

- [ ] A pack with the two nodes loads in a released KilasFlow build with no KilasFlow code change.
- [ ] The trigger starts a workflow from a signed MitraChat host event for the correct tenant only.
- [ ] The action sends a message through the MitraChat API with a credential that the embedded user picks under confinement (FEAT-r267jj).
- [ ] Each gap in the pack format that the work finds has a ticket under EPIC-g2xm4b.

# Related Files
- packs/
- docs/src/content/docs/guides/

# Findings 2026-12-07 (design round three, FEAT-35bf3e)

- The owner wants each MitraChat event as its own row in the node picker ("Order paid", "Contact tagged"). `kilasflow.hostEvent` is one node with an `events` multi-select. A picker entry that adds this node with one event selected does not exist. Decide: picker entries for each catalogue event, or one pack trigger type for each event.
- Proposed pack nodes and fields are in FEAT-35bf3e "Spec v3": Agent calls this workflow, Return to agent, Send message, Create contact, MitraChat agent.

# Dogfood 2026-12-07 (EPIC-vyjv20)

A pack with the two nodes was written from the guides and run on a local build of `bcf01113` (not a released build, so criterion 1 is not ticked):

- The trigger (`hostEvents` catalogue) started a workflow from `POST /api/v1/events` for the tenant of the key. The second-tenant case was not run.
- The action called the stand-in MitraChat API with a pack credential type (`X-API-Key`). The credential was attached by API, not picked by an embedded user.
- Pack-format gaps found, each with a ticket: BUG-mhqdqs (picker with the base URL on the credential), FEAT-9t0bgz (port titles, Path field; the picker-row decision of the earlier finding moved there), FEAT-vyh8r4 (settings show pack internals), FEAT-zgqg6k (validation without Go).
- The real MitraChat catalogue has 22 events (`apps/server/modules/webhooks/events/index.ts` on MitraChat `main`), not three.

The pack itself is MitraChat `FEAT-1sq68b`. This ticket stays the contract proof on a released build.
