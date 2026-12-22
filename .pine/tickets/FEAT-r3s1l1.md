---
id: FEAT-r3s1l1
title: Rehearse upgrades, failures and long load
status: done
priority: high
labels:
    - reliability
    - ci
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

An installation of 0.1.0 with real data had never been upgraded, no test killed a process or a database mid-run, and the longest load anyone measured was minutes. e2e/resilience does all three against real binaries.

# Acceptance Criteria
- [x] A filled 0.1.0 installation upgrades on SQLite and PostgreSQL, single and split, with everything compared
- [x] Nine failure scenarios with exactly-once checks
- [x] A soak that compares the last quarter with the second one
- [x] The upgrade runs on pull requests, the rest on main and weekly

# Implementation Plan

# Notes

See e2e/resilience/README.md. What it found: BUG-db5x03, BUG-c10ck5.

# Related Files

# Attachments

## Progress
