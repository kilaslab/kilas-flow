---
id: BUG-upg7d2
title: Workflows from 0.1.0 give the same results in 0.2.0, or the upgrade list says what changed
status: done
priority: high
labels:
    - upgrade
    - expressions
created: "2026-12-26T23:30:00Z"
updated: "2026-12-26T23:30:00Z"
---

# Description

About 140 workflows with more than 4,000 steps were run on 0.1.0, the data was upgraded, and the same workflows were run again. The outputs were compared step by step.

# Acceptance Criteria
- [x] If, Filter, Switch, the Model Selector and trigger filters read a day such as `2026-02-01` in the workflow's time zone, as an expression and n8n do: `TestADateIsComparedWithATextInTheWorkflowsZone`

# Notes

- This also moves the day in a comparison with a time that has an offset, such as an API's `2026-01-31T20:00:00Z`: it began at midnight in UTC and now begins at midnight in the workflow's time zone. The upgrade list has to say so.

# Related Files
internal/conditions/conditions.go, nodes/conditions.go, internal/triggerfilter/triggerfilter.go
