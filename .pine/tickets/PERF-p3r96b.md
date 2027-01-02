---
id: PERF-p3r96b
title: What an item says about where it came from is small again
status: done
priority: high
labels:
    - performance
    - engine
created: "2027-01-02T02:00:00Z"
updated: "2027-01-02T02:35:00Z"
---

# Description

The Resilience check `memory-many-runs` (30 runs of 12,000 items at once, one server with 512 MB) went from 416 to 449 MiB to 464 to 473 MiB, above its limit of 466. Nothing was kept longer: every item of every step has a `PairedItem`, and with `Between` and `Shared` it grew from 88 to 120 bytes, which Go allocates as 96 and 128.

# Acceptance Criteria
- [x] A `PairedItem` is at most 96 bytes, and a test holds it there.
- [x] The JSON keeps its names and values.
- [x] `memory-many-runs` needs what it did before: 434, 446 and 451 MiB in three rounds, next to 472, 473 and 473 without the change.

# Decisions
- The limit of the check stays.
- `Between` is behind a pointer, since few items have it; `Shared` sits beside `Lost`, where it takes no room.
