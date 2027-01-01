---
id: BUG-w2k7ns
title: Every 2 weeks runs every week, and a deleted Schedule trigger goes on running
status: done
priority: high
labels:
    - scheduler
created: "2027-01-01T07:10:00Z"
updated: "2027-01-01T07:10:00Z"
---

# Description

A schedule is stored as a cron expression, and cron can't leave weeks out. A Schedule trigger with 2 or more in "Weeks between triggers" started every week, so it sent or paid twice as often as asked.

Publishing also took the wrong schedules away. Deleting one of two Schedule triggers left its schedule behind, which then failed at every due time. Publishing a workflow without a Schedule trigger, or switching it off, deleted the schedules made for it over the API.

# Decision

The number of weeks is kept beside the expression (`schedules.weeks`, migration 72) and counted from the week of the last run, by weeks that begin on Sunday. The last run is carried over when the workflow is published again or switched off and on. A row from before has 0 there: the scheduler reads the rule from the live version once, when the row comes due.

# Acceptance Criteria
- [x] 1, 2, 3 and 8 weeks over a year, in Jakarta and New York: `TestEveryNWeeksLeavesTheWeeksBetweenOut`
- [x] Every chosen day of a week that counts is a run: `TestEveryDayOfAWeekThatCountsIsARun`
- [x] Publishing again, switching off and on, another hour: `TestPublishingAgainKeepsTheCountOfWeeks`
- [x] A row from before the migration: `TestARowFromBeforeLearnsItsWeeksWhenItComesDue`
- [x] SQLite and PostgreSQL: `TestTheWeeksOfAScheduleAreKeptInBothDatabases`
- [x] Only the schedules of the workflow's own triggers go: `TestPublishingTakesAwayOnlyTheSchedulesOfTheWorkflowsOwnTriggers`

# Related Files
internal/repository/schedule_weeks.go
internal/repository/schedules.go
