---
id: BUG-q7w3zd
title: '$input.all() takes the square of the number of items'
status: done
priority: high
labels:
    - expressions
    - performance
created: "2026-12-23T03:55:00Z"
updated: "2026-12-23T03:55:00Z"
---

# Description

Every item's expression wrapped the whole list again. A Set node with `{{ $json.price / $input.all().length }}` over 1,000 items took 666 ms of CPU a run, of which 80% went into maps that were thrown away.

# Acceptance Criteria
- [x] The list is made once for one invocation of a node, for `$input.all()`, `$input.<port>` and `$('Name').all()`
- [x] Every read answers as it did, and a changed result does not show in another item's
- [x] Safe for nodes that evaluate items side by side
