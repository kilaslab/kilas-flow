---
id: BUG-fz1p9w
title: An n8n If without conditions does not run after import
status: done
priority: medium
created: "2027-01-01T17:19:35Z"
updated: "2027-01-01T17:19:46Z"
---

# Description
An n8n If (version 1 and 2) without conditions imported without the parameter. The compiler then refused the workflow with "conditions is required", while the import report called it "lossy". The Filter had the same fault and was fixed before.

# Expected
Every item goes to true, as all of no conditions are met, like the Filter. Where the If asks for any of them, or nothing in the conditions can be read, the report says "blocking", as the workflow cannot run.

# Acceptance Criteria
- [x] `TestAMissingFieldIsNotBelowANumber` has an If with an empty list and one never set: both failed before, compile and run now
- [x] A node that the compiler will refuse for its conditions or rules is reported as blocking

# Related Files
- internal/interop/n8n/parameters.go
- internal/interop/n8n/same_result_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6a0e7e7c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `518b5c11` — fix(n8n): an If without conditions runs after import
- Files changed (base → working tree):

```
 internal/interop/n8n/parameters.go       | 28 +++++++++++++++++++---------
 internal/interop/n8n/same_result_test.go |  3 +++
 2 files changed, 22 insertions(+), 9 deletions(-)
```
