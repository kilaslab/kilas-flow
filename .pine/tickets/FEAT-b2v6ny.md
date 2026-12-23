---
id: FEAT-b2v6ny
title: 'Carry a large body without reading and copying it again'
status: done
priority: medium
labels:
    - engine
    - performance
created: "2026-12-23T06:10:00Z"
updated: "2026-12-23T06:10:00Z"
---

# Description

A 500 KB body through three nodes took 57 ms of CPU. A seventh went into reading it a second time, a tenth into buffers that grew while a parameter of PostgreSQL was put together, and more into text that grew the same way while node data was written.

# Acceptance Criteria
- [x] The item the handler made is the run's, where writing and reading it would give the same value; a fuzz test holds that
- [x] An array of large values makes its room once; the bytes sent are the same
- [x] Node data is written into a buffer that is used again, and kept at its size
- [x] 57 → 43 ms of CPU for that workflow, on PostgreSQL
