---
id: FEAT-p8r3mk
title: Prepare a workflow version once for all its requests
status: done
priority: high
labels:
    - engine
created: "2027-01-01T08:20:00Z"
updated: "2027-01-01T08:50:00Z"
---

# Description

A webhook or API endpoint runs from a compiled workflow in memory, but each request worked out again what feeds what, which loops there are, where the run starts and how each node treats a failure. That is the same for every run of a version, so it is made once for each trigger and shared.

# Acceptance Criteria
- [x] Runs that share the preparation, also at the same time, give the same rows, lineage, errors and output as one that prepares for itself: `TestARunFromASharedPreparationIsTheSameRun`, `TestRunsOfRandomWorkflowsAreTheSameFromASharedPreparation`
- [x] The memory of it counts toward the cache of compiled workflows
- [x] No setting, no change in what a run records

# Related Files
internal/engine/prepared.go
internal/engine/runner.go
