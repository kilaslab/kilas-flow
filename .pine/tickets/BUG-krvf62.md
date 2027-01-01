---
id: BUG-krvf62
title: Date & Time goes on with a wrong or empty setting
status: done
priority: medium
created: "2027-01-01T17:45:38Z"
updated: "2027-01-01T17:45:39Z"
---

# Description

Date & Time took a wrong setting without a word when an expression, or an agent, gave it:

- A unit that is none (`fortnight`), and `day` in Round to, left the date as it was: a reminder "in 2 fortnights" went out at once. A difference was 0, and an unknown part null.
- A Timezone, Unit, Round to, Part or Format whose expression came to nothing took its default: a customer without a time zone got a time in UTC.

# Expected

Both fail the item, with the name of the field. `day` counts as `days` everywhere. A step that keeps its results from before 0.2.0 goes on with the default for an empty setting.

# Acceptance Criteria
- [x] `TestTheDateNodeRefusesASettingThatAnExpressionGotWrong` fails before the fix and passes after it

# Related Files
- nodes/datetime.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `f7b53a1a` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `f7b53a1a` — fix(nodes): Date & Time refuses a setting that is none
