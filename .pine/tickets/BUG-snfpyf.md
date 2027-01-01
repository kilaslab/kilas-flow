---
id: BUG-snfpyf
title: NaN from a Code step becomes null without a word
status: done
priority: medium
created: "2027-01-01T17:52:33Z"
updated: "2027-01-01T17:52:34Z"
---

# Description

A Code step that returns `NaN` or `Infinity`, often the sum of a field that an item does not have, passes on `null`, since its result travels as JSON. The next step stored it, in a Data table for one, and nothing said so.

# Expected

`null` goes on, as n8n stores it, and the Console tab of the run names the fields, once per run. Both engines do the same.

# Acceptance Criteria
- [x] `TestConsoleNamesTheNumbersThatJSONDoesNotHave` fails before the fix and passes after it
- [x] The Code guide says so

# Related Files
- internal/jsrun/js/runtime.js
- docs/src/content/docs/guides/code-javascript.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `9a2f9752` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `9a2f9752` — fix(jsrun): the run names the NaN that it passes on as null
