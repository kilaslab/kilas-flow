---
id: PERF-w7dq3n
title: What finished runs leave behind, and clean-ups on a slow disk
status: done
priority: medium
labels:
    - engine
    - database
created: "2027-01-01T15:00:00Z"
updated: "2027-01-01T17:00:00Z"
---

# Description

A run that had waited kept one more copy of all its data, in its last Wait, until the run itself was deleted. On SQLite with a slow disk, clean-ups could hold others up: deleting a tenant was one transaction, old versions, kept answers and idempotency keys had no limit by size, and what was read before a delete was read in one statement, during which the write-ahead log could only grow. Two sweeps that met stopped one of them until its next turn.

# Acceptance Criteria
- [x] However a run ends, its last Wait keeps what its link shows and none of its data: `TestARunThatIsOverLeavesNoCopyInItsLastWait`, `TestTheEndOfARunEmptiesItsLastWait`
- [x] What is deleted is read before in parts of 1 MB, with a gap after a slow one: `TestReadingAheadLeavesGaps`, `TestSmallRowsAreReadTogether`
- [x] The other sweeps take at most 8 MB at a time: `TestBatchesOfLargeRowsAreCutShort`
- [x] The finished runs and the keys of a tenant that is deleted go in batches: `TestAPurgeLeavesTheDatabaseToOthersInBetween`
- [x] A sweep that meets another goes on behind it: `TestASweepGoesOnWhereAnotherWasFirst`
- [x] The index over all waits that nothing reads is gone: migration 000078

# Notes
A run that is cancelled or settled without its worker is emptied right after it ended, one at a time and when there is memory. If the server stops before that, or the run is larger than the server can read, its copy stays until the run is deleted. Runs that ended before the upgrade keep theirs too.

A purge that is cancelled while a batch is being stored answers context.Canceled or sql.ErrTxDone, whichever database/sql comes to first. Nobody sees it: the administration API lets a purge finish when its caller leaves.

# Related Files
internal/engine/ended_waits.go
internal/repository/waits.go
internal/repository/read_ahead.go
internal/repository/sweep_pace.go
internal/repository/tenant_purge.go
migrations/sqlite/000078_waits_expiry_index.up.sql
