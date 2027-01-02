---
id: BUG-w3zc9n
title: A schedule runs twice, or not at all, when the clocks change
status: done
priority: medium
labels:
    - scheduler
created: "2027-01-01T16:20:00Z"
updated: "2027-01-01T16:20:00Z"
---

# Description

`*/20 1-3 * * *` ran twice in the hour that New York has twice in November. Zones that change by half an hour, by two hours or at midnight missed a run, or a whole day.

# Acceptance Criteria
- [x] `TestAScheduleAgreesWithAClockLookedAtEachMinute`: in 17 zones, over two years
- [x] The same in all 312 zones of the time zone database, over four years, run once by hand
- [x] Away from a change, every schedule runs as before

# Related Files
internal/scheduler/scheduler.go
