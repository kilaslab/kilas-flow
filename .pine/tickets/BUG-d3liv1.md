---
id: BUG-d3liv1
title: A crash while accepting a delivery loses it
status: done
priority: high
labels:
    - reliability
    - webhooks
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the crash-database scenario on a CI runner: the claim on a delivery id is written before the run is queued. A server or database that dies between the two leaves the claim, and every retry in the window is answered as a duplicate of a run that does not exist. Published host events have the same gap, and there the publisher hanging up is enough.

# Acceptance Criteria
- [x] A retry runs a delivery whose run was never queued, once, however many retries arrive together
- [x] A retry does not repeat a delivery whose run was queued and not recorded
- [x] The same for a published event

# Implementation Plan

# Notes

The claim holds pending:<execution id> until the transaction that stores the run takes the mark off and starts the window anew. A retry that finds the mark queues under that ID, so the primary key decides. A claim whose run was stored and later deleted is still a duplicate.

# Related Files

# Attachments

## Progress
