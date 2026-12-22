---
id: BUG-js5tkl
title: A Code node's run stands still until its time limit
status: done
priority: high
labels:
    - reliability
    - code-node
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

The PostgreSQL soak had one Code node run of a trivial body that ended at its time limit after 25 s. Repeated outside the server it came back once in 778,000 jobs, with a stack dump: the worker's garbage collection was stopping the world and waited for the goroutine that blocks in read(2) on stdin. That is go.dev/issue/81759, in Go since 1.26 and not fixed in 1.27.5: a collection that starts as a goroutine enters a system call can miss it.

# Acceptance Criteria
- [x] The worker waits for frames in the runtime's poller, not in a blocking read
- [x] A child with the race window widened in the runtime hangs with a blocking read and never with a polled one

# Implementation Plan

# Notes

With the window widened by an overlay of runtime/proc.go: 28 hangs in 6,766 round trips with a blocking read, none in 72,901 with a polled one. Drop polled() once the toolchain has the fix.

The server waits for each worker process in a blocking call too (pool.go, cmd.Wait), so the same fault can hold it until its next timer is due. The queue's ticker keeps that to milliseconds.

# Related Files

# Attachments

## Progress
