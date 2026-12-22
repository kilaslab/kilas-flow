---
id: BUG-idmk1l
title: A retry repeats the work of a server killed after it
status: done
priority: high
labels:
    - reliability
    - api
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the kill-processes scenario on a CI runner: row-0047 was written 2 times. The outcome of a request with an Idempotency-Key is recorded after its work's transaction. A server killed between the two leaves the key in flight, and a retry after the two-minute lease does the work again: a second row, or a second run.

# Acceptance Criteria
- [x] A run, a tool call and an insert commit with the answer their key replays
- [x] Work whose key was lost to a retry is undone
- [x] A publish without an eventId reaches each workflow once across retries
- [x] Nothing changes for a request without a key

# Implementation Plan

# Notes

The store calls atcommit.Run at the end of its transaction, and the idempotency service records the outcome there. Upsert stays outside it: it is not one transaction, and repeating it updates the row it wrote.

# Related Files

# Attachments

## Progress
