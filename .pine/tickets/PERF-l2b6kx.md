---
id: PERF-l2b6kx
title: A Code step in a loop fetches every item of the step it looks back at
status: done
priority: medium
labels:
    - code
created: "2027-01-01T15:10:00Z"
updated: "2027-01-01T16:30:00Z"
---

# Description

`$('Name').item`, `.first()` and `.last()` handed the code all items of that step, on every turn of a loop: 2,000 turns over 2,000 rows took 12 s, and 5 s or less without the look back.

# Acceptance Criteria
- [x] Up to eight items are fetched one by one, then all at once: `TestOneItemOfAnotherNodeIsFetchedAlone`
- [x] What the code reads and changes is the same, also in random order, on both JavaScript engines
- [x] 2,000 turns take about 3 s. `.all()` on each turn costs what it did

# Related Files
internal/jsrun/js/runtime.js
internal/jsworker/pool.go
