---
id: FEAT-2m24nh
title: 'Top SaaS app nodes via packs: Airtable, Google Calendar/Docs, Notion, Supabase, GitHub'
status: doing
priority: medium
labels:
    - n8n
    - parity
    - node-catalog
parent: EPIC-8rbys7
created: "2026-09-23T01:17:55Z"
updated: "2026-12-15T00:00:00Z"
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
- [ ] Airtable, Google Calendar, Google Docs, Notion, Supabase and GitHub import and run, in that order of priority
- [ ] Each generated pack has an importer mapping entry and a credential type with a test probe

# Implementation Plan

This long tail is what the declarative converter (FEAT-ed6wdy) and packs exist for. Prioritise by this table: Airtable, then Google Calendar and Docs (sharing the Google OAuth2 from Drive/Gmail), then Notion, then Supabase, then GitHub. Add an importer mapping entry for each generated pack.

# Notes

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
