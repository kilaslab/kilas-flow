---
id: BUG-wa1tdl
title: A short Wait fails its run when the database is slow
status: done
priority: high
labels:
    - reliability
    - engine
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the cut-off-worker scenario on a CI runner: a Wait of eight seconds whose suspension could not be stored for longer than that failed the run with 'approval request has expired: the deadline is in the past'.

# Acceptance Criteria
- [x] A pause that is over by the time it is stored goes on at once
- [x] A wait for somebody ends as it does when nobody comes

# Implementation Plan

# Notes

validateSuspend no longer refuses a passed deadline; the wake-up is armed for now.

# Related Files

# Attachments

## Progress
