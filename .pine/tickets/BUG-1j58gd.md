---
id: BUG-1j58gd
title: A number condition takes an empty field for 0
status: todo
priority: medium
created: "2027-01-01T20:21:14Z"
updated: "2027-01-01T20:21:14Z"
---

# Description

A number condition read an empty text, which a blank cell or form field gives, as 0: *is empty* was
false for it and *is equal to 0* true, so the item took the wrong branch of an If, Filter, Switch or
Model Selector. n8n has read it as empty since If 2.3.

The import dropped the version of n8n's conditions, so an older one could not be told apart: in the
first If `"5"` is not 5, and before 2.2 the word "false" is true. A Switch rule without conditions got
nothing, where n8n sends it every item. The export of a Switch wrote no version, and n8n takes that
for its first.

# Acceptance Criteria

- [x] 836 condition and value pairs over If 1 to 2.3, Filter 1 to 2.3 and Switch 1 to 3.4 run in n8n 3.7.9 and here, and differ only where n8n stops the step
- [x] A step saved with 0.1.0 compares as it did
- [x] The export names the version that compares as the step does here

# Related Files
- internal/conditions/conditions.go
- internal/interop/n8n/parameters.go
- internal/workflow/old_results.go
