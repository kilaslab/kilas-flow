---
id: BUG-1qxwyc
title: An imported Set of version 2 writes a number as text
status: done
priority: medium
created: "2027-01-01T17:58:13Z"
updated: "2027-01-01T17:58:15Z"
---

# Description
In version 2 of n8n's Set, a Number value that arrives as text becomes a number: `"42"` from an expression is written as 42. n8n's documentation says so, and that version 1 writes the text. An imported Set of version 2 wrote the text, so a later sort, sum or comparison got `"42"`.

# Expected
Version 2 writes the number, version 1 the text. What is no number goes through as it is, as before.

# Acceptance Criteria
- [x] `TestAnOldSetWritesWhatItsExpressionsGive` has a number as text for both versions, and failed before

# Related Files
- internal/interop/n8n/parameters.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `a813d41c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `b9062f10` — fix(interop): a Set of version 2 makes a number of a number in text
- Files changed (base → working tree):

```
 internal/interop/n8n/parameters.go       | 20 +++++++++++++++++---
 internal/interop/n8n/same_result_test.go | 11 ++++++-----
 2 files changed, 23 insertions(+), 8 deletions(-)
```
