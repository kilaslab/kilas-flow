---
id: BUG-vd2gby
title: Runs that remove the same duplicates at once end with a deadlock on PostgreSQL
status: todo
priority: medium
created: "2027-01-01T20:41:27Z"
updated: "2027-01-01T20:41:27Z"
---

# Description

On PostgreSQL, runs at the same time that bring the same values to a Remove Duplicates with a history in
another order waited for each other. PostgreSQL ended one of them after a second with "deadlock detected",
and its run failed: 161 of 480 claims by 12 workers.

# Decision

Every claim writes in the order of the digests. The IDs are reserved in the order of the items, because the
history forgets by them. Trimming skips rows that another claim holds; the next claim takes those. SQLite has
one writer and stays as it is.

# Acceptance Criteria

- [x] `TestDedupeKeysRacingInAnyOrderDoNotFail` (fails without the change)
- [x] `TestDedupeKeysOfOneClaimAreForgottenInItsOrder`
- [x] 0 of 15,402 claims failed, at the same speed

# Related Files
- internal/repository/dedupe.go
