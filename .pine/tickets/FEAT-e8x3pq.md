---
id: FEAT-e8x3pq
title: 'Parse an expression once'
status: done
priority: medium
labels:
    - expressions
    - performance
created: "2026-12-23T05:50:00Z"
updated: "2026-12-23T05:50:00Z"
---

# Description

Each `{{ }}` was parsed again for every item. In a workflow that splits 1,000 items and computes two fields for each, a tenth of the CPU went into that.

# Acceptance Criteria
- [x] The tree of an expression is remembered by its text, 2,048 of them of up to 1,024 characters each
- [x] A tree is never changed, so runs of every tenant share it safely side by side
- [x] An expression that does not parse says why each time
