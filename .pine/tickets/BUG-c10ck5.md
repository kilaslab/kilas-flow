---
id: BUG-c10ck5
title: A clock that jumps ahead makes a living run start again
status: done
priority: high
labels:
    - reliability
    - engine
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the failure scenarios (clock-forward): when the wall clock steps ahead by more than a lease (a laptop waking, a resumed virtual machine, a large NTP correction), every held lease expires at once and a sibling worker of the same process takes over runs that are still running. Their steps happen twice.

# Acceptance Criteria
- [x] After a forward step, no run held by a living worker is taken over.
- [x] A run whose worker had died is still taken over, at most one lease after the step.
- [x] Claims cost nothing extra on a clock that keeps time.

# Implementation Plan

# Notes

internal/repository/lease_clock.go compares the wall clock with the monotonic clock at every claim. Skew between machines stays the operator's (NTP).

# Related Files

# Attachments

## Progress
