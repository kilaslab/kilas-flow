---
id: BUG-pmr7f3
title: A Schedule trigger replaces a number that it cannot use
status: done
priority: medium
created: "2027-01-01T17:42:13Z"
updated: "2027-01-01T17:42:16Z"
---

# Description

A Schedule trigger replaced a number it could not use without a word, and ran at other times than asked:

- Every 0 or -5 minutes, or a text that is no number: every 5 minutes. Every -2 hours: every hour.
- Every 1.5 hours: every hour.
- An hour, a minute or a weekday as an expression: midnight, or Sunday.
- An interval that does not exist, such as `fortnights`: every day.

# Expected

Such a rule is refused when the workflow is saved for use, with the rule and the field. One that is active keeps its times.

# Acceptance Criteria
- [x] Failing tests first: the schedule cases of `TestATriggerRefusesSettingsItWouldOnlyIgnore`
- [x] A number as text still counts, and a number of another unit that the form no longer shows is not checked

# Related Files
- internal/scheduler/settings.go
- nodes/webhook.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `1c092e62` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `e70cb728` — fix(scheduler): a schedule refuses numbers that it would replace
- Files changed (base → working tree):

```
 .pine/tickets/BUG-p6x9k1.md    | 41 +++++++++++++++++++++
 internal/scheduler/settings.go | 82 ++++++++++++++++++++++++++++++++++++++++++
 nodes/access_settings_test.go  | 12 +++++++
 nodes/webhook.go               |  1 +
 4 files changed, 136 insertions(+)
```
