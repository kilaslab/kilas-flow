---
id: FEAT-tjcr13
title: 'Human validation errors across dashboard: field labels not keys, no ''422 —'', inline + cleared on edit, 404 back action'
status: done
priority: medium
labels:
    - ux
    - errors
parent: EPIC-8rbys7
created: "2026-09-23T01:34:44Z"
updated: "2026-12-02T18:10:03Z"
---

# Description

Users see messages like `422 — credential field "name" is required` (the header name, not the Name field), regexes, and stale alerts.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-ops; finding ids: OPS-14). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Inline, field-level messages in plain language ("Column name must start with a letter…").

# Steps to Reproduce

1. New credential → HTTP Header Auth, fill Name only, click Save. 2. Datastore → Add column "full name", then "email" twice. 3. New schedule → cron "every day at 9". 4. Open /app/workflows/wf_doesnotexist.

# Expected

Labels instead of keys, no status codes, rules shown before submit, errors attached to the offending field and cleared on edit, and 404s with a "Back to workflows" action.

# Actual

(1) "422 — credential field "name" is required". "name" is the Header name key, so users who did fill the Name field are confused. The alert then stays after the fields are fixed and a later Test runs. (2) `422 — datastore: invalid column name "full name", want 1-63 bytes matching ^[a-zA-Z][a-zA-Z0-9_]*$`, and for an exact duplicate `column name "email" collides with "email" differing only in case`. (3) `422 — invalid cron expression: expected 5 to 6 fields, found 4: [every day at 9]`, while the hint says "Five fields". (4) "Workflow editor could not be loaded / 404 — workflow not found / Try again", with no link back, and retrying can't help.

# Acceptance Criteria
- [x] problem+json `errors[].location` maps to form fields on the client, and the server names field labels
- [x] The "NNN —" prefix is stripped, and errors clear when the field is edited
- [x] Rules are shown before submit (column name rules, cron hint consistent with the parser)
- [x] 404 pages offer a "Back to …" action instead of "Try again"

# Implementation Plan

Map problem+json `errors[].location` to fields on the client, and have the server name the field label. Strip the "NNN —" prefix in message(), clear formError on input, and give 404s a back action.

# Progress

2026-12-03, branch `work-validation-errors`:

- Server: `internal/fielderr` marks a refusal with its body field; `fieldProblem` / `invalidProblem` in `internal/api/handlers/problem.go` answer it with `errors[].location` (`body.cron`, `body.name`, `body.columns[i].name`, `body.type`, `body.key`). Cron, column name and type, data table name and variable key refusals are reworded as sentences that start with the field's label. Status codes unchanged.
- Client: `message()` no longer prints the status; `fieldErrors()` reads the locations; `FormErrors`, `describedBy`, `focusFirstInvalid` (`web/src/lib/dashboard/form-errors.svelte.ts`) and `field-error.svelte` are the shared recipe. Applied to schedules, data table create/rename, add column, inline column rename, variables add/edit, workflow create/rename and the API key label.
- Rules before submit: column name hint and client check (`columnNameProblem`), cron hint checked against the real parser (5 fields, or 6 with seconds first, `TZ=`/`CRON_TZ=` prefix, no `@hourly` descriptors).
- 404: execution and data table pages offer "Back to …"; the workflow editor already did (BUG-hmp85t).

Criteria 1 and 2 stay open for one surface: the credential form and `internal/credentials` belong to another ticket's owner in this sweep. `credential field "name" is required` still names the key, and the credential dialog still keeps one alert until the next submit. It needs a `fielderr.New("fields.<key>", "<Label> is required")` from `internal/credentials` and `FormErrors` in the credential dialog; both helpers are exported for that.

2026-12-03, branch `work-credential-finish` (the credential surface, which closes criteria 1 and 2):

- Server: `credentials.Validate` and the store's own checks (name, changed type, the redaction placeholder on create, an external reference in a non-secret field) return `fielderr` refusals at `type`, `name` and `fields.<key>`, worded with the field's label: `Header name is required.` in place of `credential field "name" is required`. `handlers/credentials.go` answers them with `invalidProblem`, on create, update and the unsaved test. A scope on a SQLite credential is located at `allowedDomains`. Status codes unchanged; `detail` text changed.
- Client: the credential dialog uses `FormErrors`, `describedBy`, `focusFirstInvalid` and `field-error.svelte`. Its own checks (name, required fields, JSON that does not parse) are set into the same `FormErrors`, all at once, and a server refusal lands under the same field. The dialog alert shows only a failure about no field on screen. `FormErrors` takes a function for a form whose inputs change with a choice (the credential type).
- No CLI or SDK test pinned the old text; `make smoke-cli-examples` and `make sdk-test` pass.

# Notes

Related (from the audit): none

# Related Files

agents/ux-ops/11-cred-header-empty-save.png, agents/ux-ops/23-col-err-fullname.png, agents/ux-ops/23-col-err-email.png, agents/ux-ops/37-schedule-errors.png, agents/ux-ops/53-workflow-404.png; web/src/lib/api/http.ts `message()`.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `28533a26` — merge: credential refusals under their field, Connected as, JWT fields by key type (FEAT-tjcr13, FEAT-fqmh01)
  - `054d3907` — FEAT-tjcr13, FEAT-fqmh01: located credential errors, "Connected as", JWT field visibility
  - `860e2079` — merge: validation refusals located on their field and worded for a person (FEAT-tjcr13)
  - `a78c4d2f` — FEAT-tjcr13: changelog entry and ticket progress
  - `b0b2f7fd` — FEAT-tjcr13: dashboard forms show a refusal under its field, without the status
  - `a0233767` — FEAT-tjcr13: the API locates a refused field and words it for a person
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
 .pine/MEMORY.md                   |    5 +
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
 1799 files changed, 308113 insertions(+), 9034 deletions(-)
```
