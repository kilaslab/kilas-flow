---
id: BUG-c8k3wr
title: 'With a few callers more than fit in the line, a server answers a tenth as many requests'
status: done
priority: high
labels:
    - performance
    - engine
created: "2027-01-01T09:55:00Z"
updated: "2027-01-01T10:45:00Z"
---

# Description

A request whose run can start in the process that took it waits in a line for a place, and eight to a place may wait. Any more goes to the queue in the database at once, where a run costs many times as much. The workers that take it from there have every other turn, so the requests in the line get fewer places too, more of them are left over, and the server falls to a fraction of what it does with one caller less.

# Acceptance Criteria
- [x] Callers beyond the line cost waiting time, and not throughput
- [x] As many wait as the memory of a small server allows
- [x] Requests whose turn is far off still go to the queue after a second
- [x] Runs of a workflow with large runs wait as before
- [x] Other tenants get their turn as before, and a server that stops waits no longer for the line

# Implementation Plan

# Notes

# Related Files

internal/engine/fast_slots.go

# Attachments

## Progress
