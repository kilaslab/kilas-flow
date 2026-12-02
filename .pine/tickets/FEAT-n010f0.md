---
id: FEAT-n010f0
title: 'SaaS integration playbook: one end-to-end page from host control plane to production (plus agent-as-tool recipe)'
status: done
priority: high
labels:
    - docs
    - saas
    - embedding
parent: EPIC-62zt4j
created: "2026-09-23T02:07:33Z"
updated: "2026-12-02T16:39:53Z"
---

# Description

A host SaaS team needs one page that walks the whole integration in order. Today the pieces are scattered over the embedding guide, the tenancy concept page, the example READMEs and code comments, and some of them contradict each other. Examples: the embedding guide says keys are "minted at the store layer", although the operator tenant API exists; it says the SDK is not on npm while the SDK README says `npm install`; and it says the Data table node will arrive "once it lands", although it exists.

# Acceptance Criteria
- [x] One page covers, in order: provisioning tenants from the host control plane; storing and rotating tenant keys; mapping host roles to scopes; building the list and create UI with the tenant key; minting embed sessions and seeding confinement; proxying activation; provisioning credentials; dispatching host events into workflows; idempotency; tenant deletion; observability
  - Evidence: `docs/src/content/docs/guides/saas-playbook.md`, sections 1 to 11 in that order, plus a go-live checklist. It links to the deep pages rather than repeating them.
- [x] A recipe for a workflow used as a synchronous tool by the host's own AI agent: Webhook + Respond to Webhook, `webhook.response_timeout`, idempotency, and schema ownership
  - Evidence: the "Recipe" section of the playbook. The two nodes were run against a built binary (`200 {"orderId":"A-1001","status":"shipped"}`; a repeated `X-Tool-Call-Id` answered `{"duplicate":true,...}`).
- [x] Every command and snippet on the page is verified in CI, or taken from the tested reference host
  - Evidence: `e2e/tests/saas-playbook.spec.ts` reads the page and runs its five `sh` blocks in order against a built binary with authentication on (provision, rotate, embed session, credential, tenant delete), builds the recipe's workflow from the two node `json` blocks and calls it, and compares the quoted contract with the server's answer. `make docs-snippets-check` type-checks the eight `js`/`ts` blocks against `sdk/src`. A block added without a spec step, a renamed SDK method or a field the API does not take fails CI (each was broken on purpose and seen to fail).
  - Verified by assertion in the spec, not by comparing text: the answers shown as comments inside the `sh` blocks (`# 201 {…}`, `# 200 {…}`). The `fetch` call in "Call it from your agent" is type-checked; the spec sends the same request with its own code. The `text` diagram is not code. Prose such as the answer table (`500`, `504`, `429`) is not covered.
- [x] The stale embedding-guide statements are corrected (the store-layer key, the npm status, "once it lands")
  - Evidence: "once it lands" and the Data table node fixed; "the import response is the only call that reports the webhook address" fixed (`GET /workflows/{id}/webhooks` does too); the SDK datastore-method claim fixed; step 5 now prefers answering with the run id. The "minted at the store layer" text was already gone on main, and the guide's "SDK is not on npm yet" is correct (no tag exists; `guides/sdk.md` says the same).

# Implementation Plan

# Notes

Source: the 2026-09-23 host-SaaS integration review (gaps D1 and D8). Product gaps are in EPIC-7c3ry9.

# Related Files

# Attachments

## Progress (2026-11-27)

- The playbook lives at `guides/saas-playbook.md` and is the first link of the Embed track on the landing page.
- Behaviour the code showed that the old docs did not say, now in the playbook: a tenant needs no user account to be embedded (tenant + key is enough); a tenant key mints its own successor with `POST /api-keys` and the new key revokes the old one; the embed confinement is read from the workflow's active revision (the latest if none is active) at mint time and fixed in the token, so credentials must be referenced in the document before the mint.
- Contradiction left for a code-side fix: `sdk/README.md` still says `npm install @kilasflow/sdk` under Install, while no `sdk-v*` tag exists and `docs/.../guides/sdk.md` says the package is not on npm. The docs side is correct; the README is outside `docs/`. Also `sdk/examples/reference-host/server.mjs:328` says the SDK has no datastore methods, which is no longer true.

## Progress (2026-12-02)

- The spec found one wrong value on the page: the contract example showed `"versionId": "ver_…"`, and version ids start `wfv_`. Fixed.
- The recipe's note that the tested run used `"authentication": "none"` is gone: CI now runs the two nodes as printed, with a header credential, and checks the `401` without it and the `duplicate` answer for a repeated call id.
- `sdk/README.md` Install: the README ships inside the package, and `sdk/test/release.test.mjs` forbids it to say whether the package is on npm. So it now labels both paths (from a release, from a checkout) and points to `guides/sdk.md` for which one works today. It no longer presents `npm install` as the only path.
- `sdk/examples/reference-host/server.mjs`: the claim that the SDK has no datastore methods was already corrected on main by 1bcce3e6 (FEAT-2kx0hx). Checked against `sdk/src/server.ts`, which has `insertDatastoreRow`, `listDatastoreRows` and the rest. No change needed.
- The reference host is now run in CI by `e2e/tests/embed-quickstart.spec.ts` (FEAT-6qzza1).

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `86fe4117` — merge: embed quickstart and SaaS playbook run from their pages in CI (FEAT-6qzza1, FEAT-n010f0)
  - `3ffa240d` — FEAT-n010f0: run every command of the SaaS playbook in CI with authentication on
  - `10693549` — merge: integrator docs IA, events in and out, SaaS playbook (FEAT-1mxtsn, FEAT-prw1hw, FEAT-n010f0)
  - `b9cad511` — FEAT-prw1hw, FEAT-n010f0: state exactly what a run-scoped key can read, and what a missing error workflow reports
  - `7dd4beda` — chore(pine): progress notes and acceptance evidence for FEAT-1mxtsn, FEAT-prw1hw, FEAT-n010f0
  - `bb70c2af` — FEAT-n010f0: SaaS integration playbook and the agent-as-tool recipe
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    2 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    6 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1725 files changed, 287738 insertions(+), 8313 deletions(-)
```
