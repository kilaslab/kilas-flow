---
id: FEAT-a3dwj2
title: 'Dashboard IA: Overview with stats, Help menu, theme toggle (light palette unreachable), packs/embed settings'
status: done
priority: medium
labels:
    - dashboard
    - ux
    - ia
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T18:20:12Z"
---

# Description

Compared with n8n's sidebar, KilasFlow has no Overview, templates, variables, help or theme choice, although a light palette ships in app.css.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-22). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** The sidebar has Overview (workflows, credentials and executions tabs plus production-execution stats), Templates, Projects, Variables, Insights and Help (docs, forum, what's new, about), with Settings covering Users, API, Community nodes, Log streaming and so on.

# Steps to Reproduce

1. Look at the sidebar on any dashboard page. 2. Search the web source for a theme switch.

# Expected

At minimum a Help menu, an Overview with counts and recent failures, and a Variables page (see OPS-23), with a theme option if light mode is meant to ship.

# Actual

The nav is Workflows · Executions · Schedules · Credentials · Datastores · Settings, plus a language select. It has no Overview or stats, templates, projects or folders, variables, help or docs link, user menu, packs (node pack) management, or embed and tenant settings (those are API-only). Settings holds Account (empty when auth is off), API keys and "About" (status and SHA). A light palette exists in app.css:140 ([data-theme='light']), but nothing sets it: no toggle and no prefers-color-scheme hook. What does exist works: aria-current on the active link, title tooltips when collapsed, collapse state persisted in localStorage (`kilasflow.sidebar.collapsed`), and a hamburger at 768 px.

# Acceptance Criteria
- [x] An Overview page with counts and recent failures
- [x] A theme option (system / dark / light) that sets `data-theme`
- [x] A settings surface for node packs and embed/tenant configuration (currently API-only), or a documented decision not to have one
  - Decided 2026-12-03 (owner decision in the backlog sweep): no tenant-facing form. Packs load from `packs.dir` at startup, embed origins and keys are server configuration, and tenant settings sit on the operator API, so a tenant-scoped page has nothing to read or save. The Settings page says so and links the three docs pages. An operator-scoped config view would be a new ticket.

# Implementation Plan

Plan the IA additions as tickets, and add a theme item to the language/footer area that sets data-theme on <html>.

# Notes

Related (from the audit): none

## Progress (2026-12-03)

- **Overview.** `/overview`, first in the sidebar. One request to a new operation, `GET /api/v1/overview` (`get-overview`), returns the caller's tenant's counts: workflows and schedules with how many are active, credentials, and the executions that started in the last 24 hours by outcome with the five newest failures (workflow names joined on the server). Every figure links to the list it counts. A workspace with no workflow and no execution shows one empty state that leads to the workflow list, where the samples are. Opening the app still lands on `/app/workflows` (FEAT-p01rcw decided that); making the Overview the landing page is the owner's call.
- **Cost of `get-overview`.** Five aggregate queries, each starting from `tenant_id = ?`: two `GROUP BY active` counts (workflows, schedules), one credential count, one `GROUP BY status` count and one `LIMIT 5` listing over executions. The execution queries range over `idx_executions_tenant_started` from the start of the window, so they cost what the tenant started in the last 24 hours, not its whole history; `status` is not in that index, so each of those rows is a row read. The failure listing is skipped when the count finds none. The window is fixed and not a parameter, because it is the bound. A tenant starting millions of executions a day would want `status` added to that index; no migration was added for that.
- **Help.** Already met by FEAT-p01rcw (`help-menu.svelte`: documentation, API reference, OpenAPI, What's new, version, shortcuts). Nothing changed.
- **Theme.** A menu of three radio items in the sidebar footer and the mobile sheet (`theme-menu.svelte`), owned by `$lib/design-system/theme.svelte.ts`: stored as `kilasflow.theme`, written to `<html data-theme>`. `app.html` sets it in an inline script before first paint. Dark stays the default: a browser that never chose gets no attribute, and the OS preference is followed only under System, as FEAT-6m295t asks. An embed whose host names a theme holds `data-theme` (`holdTheme`), so the viewer's choice never repaints it; an embed with no theme follows the viewer's choice. The `theme-color` meta already follows `data-theme` through `watchThemeColor`. FEAT-6m295t's palette work is untouched.
- **Packs, embed and tenant settings: left unticked, decision needed.** There is nothing a tenant-scoped page could read or save: node packs are loaded from `packs.dir` at startup, embed origins and the signing key come from the server configuration, and tenant settings are on the operator API (`/tenants/{id}`), which a tenant's own credential is refused. A real surface needs a new operator-scoped read of instance configuration and a decision about who may see it, which is its own ticket. What was added instead: a Settings section, "Node packs, embedding and tenants", that says these are set by the operator and links to the three documentation pages. Recommended: record the decision not to have a tenant-facing form, tick this box on that basis, and open a separate ticket if an operator console is wanted.
- **Light theme problems seen while reviewing, for FEAT-6m295t** (seen by eye at 1280 px, not measured): the editor's node tile border is near-black on white; the Svelte Flow attribution is faint; disabled toolbar icons (undo, redo, save) nearly vanish; the Draft status dot on the workflows list is pale grey on white; disabled options in a list (50% opacity) are faint; the editor toolbar and the Settings page each show two filled turmeric buttons. Also in both themes: the language select is clipped to two letters in the collapsed sidebar rail.

# Related Files

agents/ux-ops/03-workflows-empty.png, agents/ux-ops/47-sidebar-collapsed.png, agents/ux-ops/45-768-workflows.png; `grep -rn "data-theme" web/src --include=*.svelte` returns nothing.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (5):
  - `2cc31aad` — merge: dashboard Overview, theme choice, schedule dialog with server-side cron preview (FEAT-a3dwj2, FEAT-3t112f)
  - `9970c337` — FEAT-3t112f: schedule dialog with a searchable workflow picker, cron preview and time zone
  - `497ce758` — FEAT-a3dwj2: Overview page, theme choice and the instance settings pointer
  - `6e43fe59` — FEAT-a3dwj2: API operations for the overview and the schedule preview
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
 .pine/MEMORY.md                   |    6 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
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
 1851 files changed, 316726 insertions(+), 10131 deletions(-)
```
