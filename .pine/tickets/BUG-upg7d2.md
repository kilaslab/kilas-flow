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

About 140 workflows with 5,400 steps were run on 0.1.0, the data was upgraded, and the same workflows were run again. The outputs were compared step by step.

# Acceptance Criteria
- [x] If, Filter, Switch, the Model Selector and trigger filters read a day such as `2026-02-01` in the workflow's time zone beside a date from an expression: `TestADateIsComparedWithATextInTheWorkflowsZone`

# Notes

- Between two texts, one without an offset is still read in UTC, as in 0.1.0. n8n reads it in the workflow's time zone.

# Related Files
internal/conditions/conditions.go, nodes/conditions.go, internal/triggerfilter/triggerfilter.go
