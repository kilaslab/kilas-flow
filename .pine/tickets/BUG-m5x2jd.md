---
id: BUG-m5x2jd
title: 'Saving many large runs together takes several times their memory'
status: done
priority: high
labels:
    - engine
    - performance
created: "2026-12-23T07:40:00Z"
updated: "2026-12-23T07:40:00Z"
---

# Description

Finished runs that need not be saved before their answer are written up to 250 at a time, whatever their size. On PostgreSQL one statement then carried up to 64 MB, which the driver holds twice more while it sends it. One caller of a workflow over 1,000 items took the server to 1 GB.

# Acceptance Criteria
- [x] A write takes the oldest runs up to 2 MB, and always one
- [x] Runs past that go out at once and in order, without waiting for the next turn
- [x] 1,000 items, one caller: 1,035 to 590 MB at the most and a third more runs; 500 KB bodies, four callers: 1,574 to 740 MB
