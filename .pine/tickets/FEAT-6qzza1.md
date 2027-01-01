---
id: FEAT-6qzza1
title: Embed quickstart and reference-host walkthrough, tested in CI against a cross-origin host
status: done
priority: high
labels:
    - docs
    - embedding
    - e2e
deps:
    - BUG-b3p8va
parent: EPIC-62zt4j
created: "2026-09-23T02:04:34Z"
updated: "2026-12-02T16:39:52Z"
---

# Description

The integrator's first 15 minutes: keys, provisioning, minting a session server-side, mounting the iframe, and receiving editor and execution events. Today this path is blocked by BUG-b3p8va, and two of its snippets don't parse.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: docs-saas; finding ids: DOC-12). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-62zt4j/`.

**n8n:** n/a

# Steps to Reproduce

1. `guides/embedding.md:58-75`: `const imported = await tenant.client.importWorkflow({ … workflow: { … connections: {} }` is followed directly by `const workflowId = …`. The closing `});` is missing.
2. `sdk/README.md:248-267`: `const editor = mountWorkflowEditor({ … onEvent(event) { … } }` is followed by `editor.unmount();`. The closing `});` is missing.

# Expected

Samples that compile, checked in CI (for example by extracting fenced `js`/`ts` blocks and running `tsc --noEmit` against the SDK types).

# Actual

A reader copying either block gets a SyntaxError.

# Acceptance Criteria
- [x] Following the page verbatim on a clean machine saves and runs a workflow in the embedded editor, and the host logs `execution-finished`
  - Evidence: `docs/src/content/docs/guides/embed-quickstart.md`. `e2e/tests/embed-quickstart.spec.ts` reads the page, runs its command blocks in order and does step 5 in a browser; the host page's Activity list shows `editor: workflow-saved` and `editor: execution-finished`, and the run has two node runs. The blocks were also run unchanged in a checkout root on ports 8080 and 4174 (2026-12-02).
- [x] A CI Playwright job runs the quickstart's host page on a different origin than the server, and fails if save or run fails
  - Evidence: the spec runs in the existing e2e job (`make test-e2e`). The host is `http://localhost:<port>`, the server `http://127.0.0.1:<other port>`. Checked by breaking it: with the allowed origin changed, or the embed signing key removed from the page, the spec fails.
- [x] Every snippet on the page is type-checked or executed in CI
  - Evidence: the five `sh` blocks are executed by the spec, the Activity `text` block is compared with the host's log, and the three `js` blocks are compared line for line with the reference host files the spec runs (`make docs-snippets-check`, in the drift job). The spec fails on a block it does not run.
  - Not run from the page: the build prerequisite is a link to Install → Building from source (`make setup`, `make build-all`), not a block; the spec uses the binary the e2e global setup built with `make build-all`. The post-release path is prose with inline commands and cannot be run until an image and an npm release exist.
- [x] Both install paths are labelled: pre-release (build from source) and post-release (published image and npm)
  - Evidence: the "Two install paths" table and "The post-release path" section. `sdk/RELEASING.md` lists the page among the statements to flip at the first release.

# Implementation Plan

Fix both blocks and add a snippet type-check.

# Notes

Related tickets: FEAT-frvez8

Related (from the audit): FEAT-frvez8 (done)

# Related Files

the line references above.

# Attachments

## Progress (2026-12-02)

- Both blocks from Steps to Reproduce are closed (`guides/embedding.md`, `sdk/README.md`). A third README block (`onEvent` with `await` outside an async function) is now a valid function.
- The CI check the ticket asked for is `make docs-snippets-check` (`docs/scripts/check-snippets.mjs`): it type-checks the `js`/`ts` blocks of the quickstart and the playbook against `sdk/src`, compares blocks marked `<!-- snippet: source <file> -->` with that file, and checks that the `js`/`ts` blocks of every other hand-written page and of `sdk/README.md` parse. Generated `reference/` pages are left out.
- The spec changes two things only: the port numbers, and the checkout is a scratch directory with `bin/` linked and `sdk/` copied, so the page's `pnpm install`, `pnpm build` and `npm install` run for real without writing into the repository.
- The spec also checks the page's boundary table: the framing policy on `/embed/*` and on the dashboard, a blocked frame from an origin off the allowlist, the `422` at mint, the `403` texts for another origin, listing, another workflow and activation, and the `404` across tenants.
- Found on the way: `sdk/examples/reference-host/.reference-state.json` holds webhook secrets and was not in `.gitignore`, although the README said so. It is now.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (3):
  - `86fe4117` — merge: embed quickstart and SaaS playbook run from their pages in CI (FEAT-6qzza1, FEAT-n010f0)
  - `4ab35c45` — FEAT-6qzza1: embed quickstart, run from its own page in CI against a cross-origin host
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
