---
id: BUG-p6x9k1
title: A form page leaves out numbers and dates and rewrites long ones
status: done
priority: medium
created: "2027-01-01T17:42:13Z"
updated: "2027-01-01T17:42:14Z"
---

# Description

A Form page, its ending and a form in a message showed only what an expression gave as text:

- A number, a date or a switch as the title, the description, a label, an option or the ending's message was left out. A row whose label was a number was not on the form at all.
- A hidden field with a number of ten million or more was filled in as `6.28123456789e+11`, so a phone or order number came back changed.

# Expected

They are shown and handed on as they are written.

# Acceptance Criteria
- [x] Failing test first: `TestAFormPageShowsNumbersAndDates`

# Related Files
- internal/webhook/form.go
- nodes/form.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `1c092e62` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `1c092e62` — fix(webhook): a form page shows numbers and dates, and keeps every digit
- Files changed (base → working tree):

```
 nodes/access_settings_test.go | 12 ++++++++++++
 nodes/webhook.go              |  1 +
 2 files changed, 13 insertions(+)
```
