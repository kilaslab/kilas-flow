---
id: FEAT-3t112f
title: 'New schedule dialog: searchable active-workflow picker, cron description, next-run preview, timezone'
status: done
priority: low
labels:
    - scheduler
    - ux
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T18:20:12Z"
---

# Description

The default path of the dialog ends in "That workflow is not activated". Cron gets no preview and no timezone.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-25). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Schedule Trigger offers interval modes (every X minutes, days or weeks) or cron, shows the workflow or instance timezone, and runs only while active.

# Steps to Reproduce

1. /schedules → New schedule.

# Expected

A searchable picker limited to activated workflows (or with those first), a cron description, a next-run preview and a timezone selector.

# Actual

"Workflow" is a native <select> listing every workflow (60+ here), preselected on "[ux-debug] bin binary download (not activated)", so the default path ends in "That workflow is not activated". The cron field shows no human reading ("Every hour at :00") and no "next 3 runs". The page says "Times are evaluated in UTC" and runs are listed in browser-local time with no zone label ("Next Sep 23, 04:00:00 PM" for `0 9 * * 1-5`). The scheduler does support a `TZ=Area/City` prefix (internal/scheduler/scheduler.go:101-103), but the form never mentions it.

# Acceptance Criteria
- [x] A searchable picker, with active workflows first or only
- [x] A human cron description and the next 3 runs, from the server's Next()
- [x] A timezone select that writes the `TZ=` prefix, with times labelled with their zone

# Implementation Plan

Filter or sort the options by active, render a cron description and next runs from the server's Next(), and add a TZ select that writes the TZ= prefix.

# Notes

Related tickets: BUG-esb9sh

Related (from the audit): BUG-esb9sh (done) covered the inactive-workflow refusal, which now works.

## Progress (2026-12-03)

- **Picker.** `search-select.svelte` (bits-ui Combobox around the dashboard's Select list parts) replaces the native select. Activated workflows come first; a workflow that is not activated is listed after them as "(not activated)" and cannot be chosen. Nothing is preselected unless exactly one workflow is activated, and a workspace with none says so under the field before submit. The client-side "that workflow is not activated" refusal is gone because the state can no longer be reached.
- **Description and next runs.** Both come from the server: `GET /api/v1/schedules/preview?cron=…&locale=en|id&count=1..10` (`preview-schedule`). The times are `scheduler.Upcoming`, which walks the same `scheduler.Next` that `ClaimDue` advances a stored schedule with; the words are `scheduler.Describe`, written from the schedule robfig's parser built (its field bit sets), not from the text, in English and Indonesian. The browser holds no cron logic: it counts fields (as before) and splits or joins the `TZ=` prefix. A refusal is the same 422 sentence `create-schedule` gives, located at `query.cron`. Cost: one parse and a few `Next` calls per request, no store; the dialog waits 250 ms after typing.
- **Timezone.** A second searchable select, filled from `GET /api/v1/schedules/timezones` (`list-schedule-timezones`): the Area/City names in the zone database the server process loads zones from (`$ZONEINFO`, then the system directories; the release image has `/usr/share/zoneinfo`), each confirmed with `time.LoadLocation`, UTC first, read once. A host with no zone database lists UTC alone. No zone list is vendored. Saving writes `TZ=Area/City ` unless the zone is UTC; a pasted prefix moves to the select; editing splits it again.
- **Zone labels.** Preview times are shown on a clock in the schedule's zone and end in its short name. The schedule list shows next and last run on the viewer's clock, also labelled. The list cannot show a Schedule Trigger row in its own zone, because `ScheduleResource` does not report the zone such a row is read in; that would be an additive field on the resource.

# Related Files

agents/ux-ops/36-schedule-new.png, agents/ux-ops/37-schedule-errors.png.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (4):
  - `2cc31aad` — merge: dashboard Overview, theme choice, schedule dialog with server-side cron preview (FEAT-a3dwj2, FEAT-3t112f)
  - `9970c337` — FEAT-3t112f: schedule dialog with a searchable workflow picker, cron preview and time zone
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
 1851 files changed, 316794 insertions(+), 10131 deletions(-)
```
