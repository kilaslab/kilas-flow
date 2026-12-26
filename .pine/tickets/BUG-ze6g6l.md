---
id: BUG-ze6g6l
title: A schedule names only a workflow of its own tenant
status: done
priority: medium
labels:
    - api
    - schedules
created: "2026-12-26T14:40:00Z"
updated: "2026-12-26T15:40:00Z"
---

# Description

`POST /api/v1/schedules` stored a workflow id without looking for the workflow. A schedule with a wrong id was made and never ran, and on PostgreSQL an id that does not exist was answered with an error of the database.

# Acceptance Criteria
- [x] Creating a schedule for a workflow the tenant does not have answers 404, and one of its own answers 201: `TestAScheduleNamesAWorkflowOfItsTenant`
- [x] An update keeps the schedule's workflow, whatever it names: the same test

# Notes

- Schedules made before keep working. One whose workflow is not there is switched off when it is due, as before.

# Related Files
internal/api/handlers/schedules.go, internal/api/routes.go
