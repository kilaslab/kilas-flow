---
id: EPIC-vyjv20
title: 'MitraChat dogfood: KilasFlow gaps found by use as a host'
status: todo
priority: critical
labels:
    - saas
    - embedding
    - mitrachat
    - dogfood
created: "2026-12-07T07:57:16Z"
updated: "2026-12-07T07:59:47Z"
---

# Description

On 2026-12-07 the orchestrator used KilasFlow the way MitraChat will: as the backend of a host SaaS, with no dashboard and no source tree. This epic holds each KilasFlow gap that the use found, in the order that MitraChat needs them. EPIC-g2xm4b keeps the delivery milestones (release, deployment, pilot, agent path). The MitraChat-side work has its own epic in the MitraChat repository (see "MitraChat side").

Rule for this epic (owner, 2026-12-07): a finding is a fact only after a second check. Each ticket says what was run, what was only read in code, and what was not checked.

# What was run

- Server: a local container, image built from `bcf01113` with `make docker`.
- A host pack written from the guides only: action `pack.mitrachat` (pack credential type, dynamic picker) and trigger `pack.mitrachatTrigger` (`hostEvents` catalogue with `order.paid`, `contact.tagged`, `conversation.message.received`).
- By API, with the operator key and then the tenant key: tenant, key, credential, data table, workflow, publish, activation.
- `POST /api/v1/events` with `order.paid`, and a stand-in MitraChat API on a private address.
- The embedded editor in a stand-in host page: manual handshake, light and dark theme, `locale: 'id'`.

The files were in the session scratchpad and are not kept.

# What worked (run)

- The whole chain: event, run, row in the data table, call to the stand-in MitraChat API with the pack credential header.
- Every setup step by API. No visit to the dashboard.
- `outbound.allowed_private_endpoints` admitted the private host API.
- `branding.theme` light and dark, `accent` and `radius`. A second `embed-session` message changed the theme of the open editor with no reload.
- `locale: 'id'` translated the editor chrome.

# Findings and where each one went

| # | Finding | Evidence | Ticket |
| --- | --- | --- | --- |
| 1 | No way to start the server without Go and pnpm; no published image | run | FEAT-na9vdc |
| 2 | `nodepackgen` is not in the image | run | FEAT-zgqg6k |
| 3 | A pack error at boot names no location (a path-naming validator exists but is not in the image) | run; validator read in code | FEAT-zgqg6k |
| 4 | A pack built from the guide's host-event fragment does not boot; no complete example exists | run; guide read a second time | FEAT-9t0bgz |
| 5 | A picker fails when the base URL is on the credential | run; cause read in code | BUG-mhqdqs |
| 6 | Trigger ports show raw event types and overlap | run | FEAT-9t0bgz |
| 7 | Node settings show pack internals to the end user | run | FEAT-vyh8r4 |
| 8 | A saved draft is not live, and the header does not say so | run; publish panel read in code, not opened | FEAT-7qyqv4 |
| 9 | Header shows the brand name; no run history | run | FEAT-nch95r, FEAT-t58m89 |
| 10 | Picker opens on AI; node names stay English | run | FEAT-nch95r |
| 11 | "Svelte Flow" attribution shows | run | FEAT-nch95r |
| 12 | Branding in the handshake is not bound to the token | run | FEAT-2yrjm2 |
| 13 | Neutral colours stay the KilasFlow neutrals in both themes | run | FEAT-2yrjm2 |

Findings from the code reviews of the same day (reported by a reviewer, not run): no credential connect in the embed (FEAT-dcahs7), thin workflow list (FEAT-c8j95c), no quota and no metering (FEAT-rdfjh1, FEAT-8zgwp6), guides that contradict the code (FEAT-aj96x2, the two statements were checked by the orchestrator).

# Order (PO, 2026-12-07)

The phase field carries the order, with the same meaning in EPIC-g2xm4b.

- **p0, release:** FEAT-na9vdc (in EPIC-g2xm4b). Needs the owner's go-ahead.
- **p1, before the pilot organisation:** BUG-mhqdqs, FEAT-7qyqv4, FEAT-vyh8r4, FEAT-9t0bgz, FEAT-2yrjm2 (with FEAT-6m295t), FEAT-t58m89, FEAT-aj96x2.
- **p2, before a second organisation:** FEAT-dcahs7, FEAT-nch95r, FEAT-zgqg6k, FEAT-c8j95c, FEAT-nr5j39, FEAT-665e8c.
- **p3, before general availability:** FEAT-rdfjh1, FEAT-8zgwp6.

Related, not moved: FEAT-bfrkyk (listen for a test event), FEAT-mh4e8g (test protocol for host-API nodes), FEAT-eqzpzq (node data panes), FEAT-kcdrcy (create a credential in the node settings), FEAT-4e376e (form attribution).

# Owner preferences that apply to every ticket here

- The embed follows the MitraChat theme colours, in light and in dark (2026-12-07).
- The product is a full workflow tool with native triggers in the picker; MitraChat events and actions are pack nodes (2026-12-07).
- Generated designs and UI use very little text.
- Do not trust a first run: check each result a second time before it is recorded as done.

# MitraChat side

Epic `EPIC-r9sdq1` in the MitraChat repository (`.pine/`, branch `pine/kilasflow-dogfood` from `main`). It holds the host work: tenant storage, CSP, SSRF allow entry, event forwarder, public routes for the pack actions, embed page, quota counter, agent tool path.

# Acceptance Criteria

- [ ] All child tickets are done.
- [ ] The dogfood run is repeated on the released image (FEAT-na9vdc) with the same pack, and each finding in the table is checked again.
- [ ] Each new finding of that second run has a ticket here.
