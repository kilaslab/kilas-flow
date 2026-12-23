---
id: BUG-c9r5mt
title: 'A run in the receiving process, when the database is slow, full or changes underneath'
status: done
priority: high
labels:
    - engine
    - stability
created: "2026-12-23T05:20:00Z"
updated: "2026-12-23T05:20:00Z"
---

# Description

A second review of FEAT-n4k8vz and FEAT-j5t2rc, each finding reproduced by a test:

1. A node that asks for the run to be saved got the failure as an ordinary error. Code that catches errors, or a node set to continue on one, went on, and the caller heard 200 for a request that was never sent.
2. After one failed write every waiting run was tried alone, 10 seconds each, while its sender waited in line.
3. The workflow's own timeout ran while the run was being saved, so an acknowledged delivery could time out before its first node.
4. A workflow switched off or replaced between the request and the save still ran. The queue checks that in the same transaction.
5. With the backlog of outcomes full, a sender that was already refused waited for room to hear so.
6. A run that ended within its first second announced no end, so its page stayed on "running".
7. A refused run was counted as started, and a tenant whose limits could not be read ran without them.
8. A query can call a function without its text showing it: as a field, through an operator, a cast, an overload or a domain, or in a foreign partition.

# Acceptance Criteria
- [x] Once a run could not be saved where it had to be, it ends, and its caller is told to come back whatever its nodes do
- [x] A write is tried run by run only if the database refused the data of one; a sender that waits longer than its 5 seconds leaves the line
- [x] The workflow's time starts when its first node can
- [x] The save itself leaves out runs of a version that is not active any more
- [x] A withdrawal never waits for room, and is only sent when nobody knows whether the row exists
- [x] The end of a saved run is announced
- [x] Unknown limits send the run through the queue, which counts in the database
- [x] A volatile function somebody defined has the query counted as writing, however it is called
- [x] Whoever reads the history finds every run that this process has answered
- [x] Tested on SQLite and PostgreSQL
