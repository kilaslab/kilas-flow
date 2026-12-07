---
id: EPIC-g2xm4b
title: 'MitraChat adoption: first production host for KilasFlow'
status: todo
priority: critical
labels:
    - saas
    - embedding
    - mitrachat
created: "2026-12-06T16:14:20Z"
updated: "2026-12-06T16:14:20Z"
---

# Description

MitraChat is the first production host for KilasFlow. MitraChat retired its in-house workflow engine and datastores (MitraChat commit `4170520e0`) and restored HTTP external tools. MitraChat has no automation product until KilasFlow replaces it. The owner confirmed full replacement on 2026-12-06.

The host-integration P0 work in EPIC-7c3ry9 is done, but it came from a paper review. This epic proves it with a real integration. Each problem that the integration finds becomes a ticket under this epic and goes above the review backlog.

The MitraChat-side work (embed page, session minting, node pack) is in the MitraChat repository. This epic tracks the KilasFlow side and the contract between the two.

# Goals

- MitraChat installs a released KilasFlow version (image and `@kilaslab/flow-sdk`). It does not copy source.
- One MitraChat organisation builds and runs a workflow end to end in the embedded editor.
- A MitraChat agent can call a KilasFlow workflow as a tool.
- KilasFlow runs in MitraChat production with authentication on and one tenant for each organisation.

# Sequence

1. First release tags.
2. MitraChat pack contract, and production deployment (parallel).
3. Vertical slice with one organisation.
4. Agent-to-workflow path.
5. Before general availability: FEAT-rdfjh1 (quotas), FEAT-8zgwp6 (metering).

Changed on 2026-12-07: the product gaps that the dogfood found are in EPIC-vyjv20, with FEAT-rdfjh1, FEAT-8zgwp6 and FEAT-t58m89 (moved from EPIC-7c3ry9). This epic keeps the delivery milestones. The phase field carries the order in both epics: p0 release, p1 before the pilot organisation, p2 before a second organisation, p3 before general availability.

# Deferred while this epic is open

- EPIC-3en6xr (visual revamp), except the surfaces that an embedded MitraChat user sees.
- The n8n parity tail in EPIC-8rbys7.
- FEAT-4jhtny (OIDC) and data-table depth.

# Decisions (owner, 2026-12-07)

- REPLACED on 2026-12-07 (second round): the product is a full workflow tool, "a cloud n8n in the MitraChat plan". A client builds automations that do not need an agent. Each trigger is native: the user selects it in the node picker on the canvas. MitraChat registers its events and actions as pack nodes, the same as any host SaaS.
- The trigger "Message received" is available. The editor shows a warning when an agent also answers on that channel (FEAT-665e8c).
- The KilasFlow AI nodes are visible. The client uses its own API key. A MitraChat agent is also a node in a workflow, and the node shows the icon of that agent (FEAT-nr5j39).
- Runs have a quota for each MitraChat plan. FEAT-rdfjh1 (quotas) and FEAT-8zgwp6 (metering) are necessary before general availability.
- REPLACED on 2026-12-07 by the last section: the embed follows the MitraChat theme colours in light and in dark (FEAT-2yrjm2, FEAT-6m295t). `branding.theme` exists.
- The Code (JavaScript) node is on from the pilot. The MitraChat `run_code` tool stays on the MitraChat Python runner. The two executors are not merged.
- The design comes first: FEAT-35bf3e.

# Open question

- Must the retired MitraChat v1 workflows and datastore rows be imported, or do organisations start empty? The owner decides before the vertical slice goes to a second organisation.

# Acceptance Criteria

- [ ] All child tickets are done.
- [ ] Each problem found in the vertical slice has a ticket under this epic.
- [ ] The open question about v1 data has a recorded answer.

# Gap analysis from the host side (2026-12-07)

Method: two read-only code reviews (KilasFlow, 22 capabilities; MitraChat `main`, 16 items) and one read of the host guides by the orchestrator as a MitraChat developer. A ticket marked done was not used as proof. Items marked (reported) come from the code reviews and were not run against a server.

## Dogfooding findings (orchestrator, checked)

- No release exists, and a host developer cannot start the server without Go 1.27, Node 24 and pnpm 10, or a local container build. kilas-dev has none of the three tools. FEAT-na9vdc is the blocker for every other host step.
- Two host guides contradict the code (embed theme, outbound notifications): FEAT-aj96x2.
- A blank workflow in an embed session cannot use the organisation's credentials and tables unless the host sends `allow` at mint (`"tenant"` opens a whole kind). This is host work, not an engine gap.

## KilasFlow gaps (reported)

| Gap | Ticket |
| --- | --- |
| No tag, image or npm package | FEAT-na9vdc, FEAT-3taswf |
| No list of past runs in the embed (the API permits it) | FEAT-t58m89 |
| An embed user cannot create a credential (Google included) | FEAT-dcahs7 (new) |
| No monthly run quota, no metering, no fair scheduling between tenants | FEAT-rdfjh1, FEAT-8zgwp6 |
| Code node: no seccomp, no review for untrusted tenants | FEAT-rm8jph, FEAT-0ynje5 |
| Picker: no row for each host event | FEAT-35y02d |
| Typed tool inputs have no description or required flag; webhook triggers declare none | FEAT-ghaexv |
| Workflow list has no trigger summary and no last execution | FEAT-c8j95c (new) |
| No "listen for test event"; node output is raw JSON | FEAT-bfrkyk, FEAT-eqzpzq |
| Data tables: no row count, no "used by workflows", four column types | FEAT-acewmh |
| Public form shows KilasFlow attribution by default | FEAT-4e376e |
| No icon for each option, no host notice on a node | FEAT-nr5j39, FEAT-665e8c |

Already there (reported): `branding.theme` light, locale `id`, host events with a pack catalogue, synchronous webhook (30 s default), durable Wait, node allow and deny for each tenant, rate limits for each tenant, tenant provisioning with the operator key, signed notifications for failed runs.

## MitraChat gaps (reported)

Tickets now exist: MitraChat repository, `EPIC-r9sdq1`, branch `pine/kilasflow-dogfood` from `main`. Items 1, 3 and 4 were checked a second time on MitraChat `origin/main` `430b6eee2`; the others are still as reported.

1. Public REST API has no route for contacts, tags, orders or agents (`routes/public-v1`). Pack actions "Create contact", "Add tag" and "Run agent" have nothing to call.
2. No system-level event forwarder: events go only to subscriptions that a user made (`webhooks.service.ts`).
3. The SSRF guard blocks private addresses and all ports except 80, 443, 8080, 8443, with no allowlist. It blocks agent tools and event delivery to an internal KilasFlow.
4. CSP: `frameSrc` and `connectSrc` do not allow a KilasFlow origin.
5. No storage for the tenant id and tenant key of each organisation (pattern to copy: `plugin_keys.fields_sealed`).
6. No route that runs an agent on a one-shot task; `generateAIResponseForAgent` exists and bills with the tag `agent_eval`.
7. Thin event payloads: `contact.tagged` has ids only; `conversation.message.received` has no channel type.
8. All new: sidebar entries and routes, plan column and counter for workflow runs, avatar columns on agents, Workflows group in the agent editor, a second database or instance for KilasFlow, a Caddy site.

Already there (reported): outbound events `order.paid`, `contact.tagged`, `conversation.message.received` with HMAC-SHA256 signatures; `POST /api/v1/messages`; HTTP tools for agents with a sync mode (60 s default); locales `en` and `id`; `run_code` is independent of workflows.

## Owner decision (2026-12-07): the embed follows the MitraChat theme colours

The embedded editor uses the MitraChat palette in light and in dark, and follows the MitraChat theme switch. This replaces the earlier "target light" decision. Work: FEAT-2yrjm2 (host neutral tokens, live theme change), with FEAT-6m295t (light palette). Host work in MitraChat: send `branding.theme` (the resolved value, not `system`), `accent` (MitraChat primary) and `radius` at each mint.

# After the live dogfood (2026-12-07)

The orchestrator ran KilasFlow as a host (pack, events, embed). The record and the product gaps are in EPIC-vyjv20. Changes to this epic:

- Moved to EPIC-vyjv20: FEAT-2yrjm2, FEAT-dcahs7, FEAT-c8j95c, FEAT-aj96x2, FEAT-nr5j39, FEAT-665e8c. The findings ticket FEAT-mveexr was split into BUG-mhqdqs, FEAT-7qyqv4, FEAT-vyh8r4, FEAT-9t0bgz, FEAT-nch95r and FEAT-zgqg6k, and then removed.
- FEAT-0rg9ht (pilot) now also depends on BUG-mhqdqs and FEAT-7qyqv4.
- Lowered to medium while this work is open: EPIC-3en6xr (except FEAT-6m295t, raised to high) and EPIC-8rbys7.
- Correction to the gap table above: the real MitraChat event catalogue has 22 events, not three.
