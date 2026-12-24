-- When a run was last taken over from a worker that died.
--
-- A run that was cut off twice makes its last attempt with no other such run
-- beside it, so that the one that brings its server down does not take the rest
-- with it (reclaim_count, 000010). The others wait for that attempt, but not for
-- hours: this says how long it has been going on. NULL is a run that never lost
-- its worker. No index: it is read only for the few runs in progress.

ALTER TABLE "executions" ADD COLUMN "reclaimed_at" timestamptz;
