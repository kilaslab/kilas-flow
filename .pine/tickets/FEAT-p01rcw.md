---
id: FEAT-p01rcw
title: 'First-run experience: stale ''Scaffolding only'' root page, /app 404, no samples/templates/help'
status: done
priority: high
labels:
    - onboarding
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T16:39:51Z"
---

# Description

A new user opening the instance URL lands on a page that says the canvas "arrives in Milestone 1", with no link to the editor. `/app` is a bare 404. Nothing in the app explains the product or offers a first workflow.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-4, OPS-5). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

# Findings

## OPS-4: First run lands on a stale "Scaffolding only" status page that does not link to the editor, and /app is a bare 404

*ux · high · onboarding*

**n8n:** Opening the instance URL goes straight to the Overview (or the owner-setup screen), with "Start from scratch" and "Try an AI agent" cards.

**Steps to reproduce:**

1. Boot the server. The log prints `http server listening addr=127.0.0.1:18080 docs=/docs openapi=/api/openapi.json` and no editor URL. 2. Open http://127.0.0.1:18080/, as README.md:95 tells you to ("run make build-all && ./bin/kilasflow and open http://localhost:8080"). 3. Try http://127.0.0.1:18080/app.

**Actual:**

"/" shows "KilasFlow · Embeddable workflow automation engine", a "Backend status" card of two GET endpoints, and the footer "Scaffolding only — the workflow canvas arrives in Milestone 1." It has no link to /app/workflows. Its only links (API reference, OpenAPI JSON/YAML) are nearly invisible at 1.48:1 contrast (OPS-19). /app renders an unstyled "404 Not Found" with no navigation, and the console logs `Not found: /app`.

**Expected:**

"/" redirects to /app/workflows (or /login when auth is on), and /app does the same. The boot log prints the editor URL. The scaffold copy goes away.

**Suggested fix:**

Replace routes/+page.svelte with a redirect (keep the status card under Settings → About). Add routes/(dashboard)/app/+page.ts that redirects to /app/workflows, and log `editor=/app/workflows` at boot.

**Evidence:**

agents/ux-ops/01-root.png, agents/ux-ops/52-app-404.png; web/src/routes/+page.svelte:154-156; README.md:95; kf-server.log line 8.

**Related:**

none


## OPS-5: No guided first workflow: no templates, sample workflow, help link or "what's new" anywhere in the app

*gap · medium · onboarding*

**n8n:** The empty Overview offers "Start from scratch" and "Test a simple AI Agent example", a Templates gallery (api.n8n.io), and a help menu (Documentation, Forum, Course, "What's new", About with version).

**Steps to reproduce:**

1. Mock an empty workflow list (route **/api/v1/workflows?** → []) or use a fresh DB. 2. Look for templates, examples, docs or help links.

**Actual:**

The empty state is "Build your first flow — A workflow starts as a private draft…" with New workflow and Import n8n buttons. No templates or sample flow exist, and the product is never explained. The dashboard has no link to /docs (the only one is on the scaffold page) and no link to the user docs in docs/src/content/docs (start/first-workflow.md exists but isn't reachable). Settings → About shows only a git SHA ("018af94"), with no changelog or what's new. "New workflow" asks for a name before anything else. Keyboard-shortcut help exists only inside the editor.

**Expected:**

A first-run path: 2-3 bundled sample workflows (for example Webhook → Set → Respond, or an Ollama agent), a template gallery or Import-from-URL, and a Help menu with docs, API reference, shortcuts, version and changelog.

**Suggested fix:**

Ship a few embedded example workflows with "Use this" on the empty state. Add a sidebar Help menu (Docs, API reference, Shortcuts, What's new from CHANGELOG.md, version).

**Evidence:**

agents/ux-ops/04-workflows-empty-state.png, agents/ux-ops/05-new-workflow-dialog.png, agents/ux-ops/40-settings.png; `grep -rn 'href="/docs"' web/src` matches only routes/+page.svelte.

**Related:**

none


# Acceptance Criteria
- [x] `/` and `/app` redirect to `/app/workflows` (or `/login` when auth is on); the status card moves under Settings → About
- [x] The boot log prints the editor URL
- [x] The empty state offers 2–3 bundled sample workflows (for example Webhook → Set → Respond, and an Ollama agent) with "Use this", plus Import from URL/JSON
- [x] A Help menu with Docs, API reference, Shortcuts, What's new (from CHANGELOG.md) and the version

# Implementation Plan

See each finding's suggested fix above.

# Notes

# Related Files

# Attachments

## Progress

2026-11-27, on `feat/epic-sweep-2026-11-27-late`:

- `/` (web/src/routes/+page.ts) and `/app` ((dashboard)/app/+page.ts) redirect to `/app/workflows`. With auth on, the dashboard layout sends a signed-out visitor to `/login`. The status card already existed under Settings → About this instance, so the root's own copy (messages/*/home.json) is removed. Verified in a browser against a built binary.
- `api.EditorURL` names `server.public_url` + `/app/workflows`, or the listen address with a wildcard host (`0.0.0.0`, `::`, empty) shown as `localhost`. It appears as `editor=` on the `http server listening` log line. Covered by a unit test and checked live.
- Left: bundled sample workflows in the empty state.
- Help menu: `web/src/lib/components/dashboard/help-menu.svelte` sits above the language select in the sidebar footer (icon-only when the rail is collapsed) and in the mobile sheet. It lists API reference (`/docs`), OpenAPI JSON (`/api/openapi.json`), What's new (CHANGELOG.md on GitHub, new tab) and a non-interactive `Version x` line from the health probe; hrefs live in `web/src/lib/dashboard/help-links.ts`. Not in the menu: a separate Docs entry (the web code has no docs-site URL) and Shortcuts (the overlay belongs to the editor, press `?` there). Left: bundled sample workflows.
- The Help menu is in the sidebar footer (help-menu.svelte, help-links.ts). It holds API reference (`/docs`), OpenAPI JSON, What's new (the CHANGELOG on GitHub) and the version from the health probe. The criterion stays open for two items: Docs, because the docs site is not published yet (FEAT-v2nenc), and Shortcuts, because the shortcut overlay is private state inside workflow-editor.svelte and needs an entry point outside the editor.
- Shortcuts added: while a workflow editor is mounted, the Help menu shows Keyboard shortcuts, which opens the editor's own overlay through `shortcutsBridge` (web/src/lib/workflow-editor/shortcuts-bridge.svelte.ts). Checked in a browser: the item is absent on the workflow list and opens the dialog in the editor. The Help criterion now lacks only Docs, which waits on the docs site being published (FEAT-v2nenc).

2026-12-02:

- Samples: three documents in `web/src/lib/samples/` (`run-by-hand`, `webhook-greeting`, `ollama-chat-agent`), each with a sticky note saying how to run it. The empty workflow list shows them under the empty state (`sample-workflows.svelte`, registry in `web/src/lib/dashboard/sample-workflows.ts`); "Use this" sends the document to `create-workflow` unchanged and opens the editor. `TestEveryBundledSampleWorkflowIsAccepted` (internal/skills/examples_test.go) runs every file in that directory through `workflow validate` (warnings fail), the undeclared-key check and `workflow create` against an in-process server with the shipped catalogue; a vitest test fails when a file is not offered or an offered sample has no file. The Ollama sample validates without a credential, but a run needs Ollama on the host and `127.0.0.1:11434` in `outbound.allowed_private_endpoints`; the card and the note say so. Not run against a live Ollama.
- Import from URL: there was no backend for it. The existing n8n import dialog gained a URL field that the browser fetches (`web/src/lib/dashboard/import-url.ts`, no credentials sent) and then sends through the same `import-workflow` request as a file or a paste. No server-side fetch was added, so no new egress surface; the cost is that the address must allow cross-origin reads, and one that does not gets a message telling the user to download the file instead. The dashboard CSP only sets `frame-ancestors`, so the fetch is not blocked.
- Help menu: Documentation added; What's new opens a dialog (`whats-new-dialog.svelte`) instead of linking to GitHub. `vite.config.ts` parses the repository's CHANGELOG.md when the web app is built (`web/src/lib/dashboard/changelog.ts`, newest release with entries, three newest entries per section, the rest linked) and inlines it as `__KF_CHANGELOG__`; a build without the file fails. The Dockerfile's web stage now copies CHANGELOG.md and `.dockerignore` lets it through. The version is still the health probe's.
- Decision to confirm: Documentation points at the docs pages in the repository (`docs/src/content/docs` on GitHub), not at https://kilaslab.github.io/kilas-flow/, because that site still answers 404 (checked 2026-12-02). Switch `DOCS_URL` in `help-links.ts` when FEAT-v2nenc publishes the site.
- Shortcuts stays as it was: listed only while a workflow editor is open, since the shortcuts are the editor's.
- Verified: `pnpm check`, `make web-test`, the Go test above, and three new browser tests in `e2e/tests/dashboard-lists.spec.ts` (samples and Use this, import from a stubbed URL including a 404, Help menu with What's new and the version) against a built binary. The Docker image build was not run.

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (9):
  - `267456bd` — merge: sample workflows, import from URL, Docs and What's new in Help (FEAT-p01rcw)
  - `eab0c9e5` — FEAT-p01rcw: sample workflows on the empty list, import from a URL, Docs and in-app What's new in Help
  - `f19983b7` — FEAT-p01rcw: the Help menu opens the editor's keyboard shortcuts
  - `89196511` — FEAT-p01rcw: the Help menu criterion stays open for Docs and Shortcuts; changelog entry
  - `c3623fac` — merge: dashboard Help menu (FEAT-p01rcw)
  - `a7045285` — FEAT-p01rcw: tick the Help menu criterion and record what the menu holds
  - `996ad290` — FEAT-p01rcw: add a Help menu to the dashboard sidebar
  - `f9d30617` — FEAT-p01rcw, FEAT-1mxtsn: / and /app open the workflow list, the boot log names the editor URL
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
