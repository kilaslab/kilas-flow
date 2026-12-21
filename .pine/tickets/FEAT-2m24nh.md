---
id: FEAT-2m24nh
title: 'Top SaaS app nodes via packs: Airtable, Google Calendar/Docs, Notion, Supabase, GitHub'
status: done
priority: medium
labels:
    - n8n
    - parity
    - node-catalog
parent: EPIC-8rbys7
created: "2026-09-23T01:17:55Z"
updated: "2026-12-21T22:30:42Z"
---

# Description

This 29-node SaaS cluster appears in 21.1% of templates. The declarative converter and packs exist for exactly this long tail.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-16). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Airtable appears in 31 templates, Google Calendar in 25, Notion in 24, Google Docs in 19, GitHub in 18, Supabase in 18, LinkedIn in 16, WordPress in 16, X in 15, YouTube in 13, Facebook Graph API in 12, Twilio in 11 and HubSpot in 8. This 29-node SaaS cluster appears in 21.1% of templates. On n8n.io/integrations, Airtable is #10, Notion #14 and Supabase #15.

# Steps to Reproduce

Import Manual → X for each node, using real instances: airtable, notion, googleCalendar, googleDocs, supabase, github, microsoftOutlook, hubspot, linkedIn, twitter, wordpress, youTube, facebookGraphApi, twilio and the n8n API node.

# Expected

The top SaaS nodes import and run.

# Actual

Every one is a blocking placeholder. Airtable, Notion and Google Calendar are unlocks #13–15.

# Acceptance Criteria
- [x] Airtable, Google Calendar, Google Docs, Notion, Supabase and GitHub import and run, in that order of priority
- [x] Each generated pack has an importer mapping entry and a credential type with a test probe

# Implementation Plan

This long tail is what the declarative converter (FEAT-ed6wdy) and packs exist for. Prioritise by this table: Airtable, then Google Calendar and Docs (sharing the Google OAuth2 from Drive/Gmail), then Notion, then Supabase, then GitHub. Add an importer mapping entry for each generated pack.

# Notes

## UI round 2 (2026-12-21)

- AC1: importer mappings in internal/interop/n8n/n8n.go (Airtable, Google Calendar, Google Docs, Notion, Supabase, GitHub) and run tests in nodes/ (airtable_run_test.go, github_run_test.go, supabase_run_test.go, notion_test.go, google_calendar_test.go, google_docs_test.go).
- AC2: shipped as native nodes rather than generated packs; each has a mapping and a credential with a Test probe (builtin.go, oauth.go). HubSpot and the *Tool variants named in the notes are not part of these criteria; open a new ticket if wanted.

Related tickets: FEAT-ed6wdy

Related (from the audit): none

# Related Files

`results-extra.json` (15 app nodes), `cluster-usage.json` (saas)

# Attachments


## Note (2026-12-03)

n8n template 19147 imports with three blocking issues left after FEAT-wzfz3d: two `n8n-nodes-base.googleCalendar` nodes and one `n8n-nodes-base.hubspot` node. Google Calendar is already in this ticket's list; HubSpot is not and should be considered with it.

## Progress (2026-12-15)

Google Calendar and Google Docs shipped as native Go nodes rather than packs,
because both reuse the Google OAuth2 client of the Drive, Gmail and Sheets
nodes: `kilasflow.googleCalendar` (event create, get, getAll, update, delete;
calendar availability), `kilasflow.googleCalendarTrigger` (event created,
updated, cancelled, started, ended; polling) and `kilasflow.googleDocs`
(create, get, update with insert text, page break, replace all and delete
range), with the `googleCalendarOAuth2Api` and `googleDocsOAuth2Api`
credential types and their test probes. n8n's `googleCalendar`,
`googleCalendarTrigger` and `googleDocs` import onto them and export back.
Template 19147's two Google Calendar nodes were not re-imported to confirm
they no longer block.

Remaining: Airtable, Notion, Supabase, GitHub and HubSpot, which each need
vendor-spec work for a pack, and n8n's AI tool variants `googleCalendarTool`
and `googleDocsTool`, which are not mapped yet.

## Review (2026-12-15)

Checked against n8n's own Calendar (1.0-1.4), Calendar Trigger (1.0-1.1) and
Docs (v2) sources. Fixed: n8n's `repeatFrecuency`/`showMeAs` keys (recurring
templates imported as placeholders), the 1.3+ Get Many default window and
expansion on import, all-day End sent as written, Docs actions left at n8n's
default object/index, Docs Create `id`/`name` and simplified Update reply, the
trigger's per-occurrence "created" for new series, lost quick edits, all-day
start/end in the calendar's zone, seen-list pruning, 410 rebaseline, and `.`/`..`
IDs. Open: a tick reads at most 20 pages (5000 events) and moves on; Docs'
`drive.file` scope cannot create in a user-made folder; get `returnNextInstance`
still imports as a placeholder.

## Progress (2026-12-15, GitHub)

GitHub shipped as a native node, `kilasflow.github`, rather than a pack: it
signs with the `githubApi` credential (PR #148) through the outbound policy,
so the token only reaches the credential's server (`api.github.com` or an
Enterprise `/api/v3`). It runs every n8n v1/v1.1 operation: issue
create/createComment/edit/get/lock, file create/edit/delete/get/list (binary
or text, files over 1 MB through the raw media type), repository
get/getIssues/getLicense/getProfile/getPullRequests/listPopularPaths/
listReferrers, release create/delete/get/getAll/update, review
create/get/getAll/update, user getRepositories/invite and organization
getRepositories, with Link-header paging (cap 10,000). `n8n-nodes-base.github`
imports onto it and exports back at 1.1; OAuth2 imports set to Access Token
with a blocking issue. Remaining for GitHub: `githubTool` (agent-tool form)
and `githubTrigger` are not mapped, the owner/repository have no list-mode
picker, and the template coverage baseline was not regenerated (the n8n
template fixtures cannot be synced here). Still open on this ticket: Notion,
Supabase and HubSpot.

## Progress (2026-12-15, Supabase)

Supabase shipped as a native node, `kilasflow.supabase`, rather than a pack:
it reuses the `supabaseApi` credential of the Supabase Vector Store (host and
secret or service role key, with its test probe) and goes through the
outbound policy, so the key only reaches the project's host; no redirect is
followed. It runs n8n v1's row resource: create, get, getAll, update and
delete against PostgREST, with built filters (eq, neq, gt, gte, lt, lte,
like, ilike, is, full text with fts/plfts/phfts/wfts; any or all), string
filters with `$N` parameters substituted as values, auto-map or
define-below rows, a custom schema through the profile headers, and Get Many
paged by offset until an empty page (Return All capped at 100,000 rows).
`n8n-nodes-base.supabase` imports onto it and exports back at 1; OAuth2
imports set to Secret Key with a blocking issue. Remaining for Supabase:
`supabaseTool` (agent-tool form) still imports as a placeholder, there is
no table or column picker, and the template coverage baseline was not
regenerated here. Still open on this ticket: Notion and HubSpot.
