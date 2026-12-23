-- Two indexes for the sweeps that delete old runs.
--
-- Deleting an execution checks execution_waits for rows that still point at
-- it, by execution alone. The index there leads with the tenant, so each check
-- read the whole table.
--
-- The sweep of runs that are not kept asks for the few that have a time to go.
-- Its index held every run; this one holds only those, in the order the sweep
-- takes them, and costs a kept run nothing.
-- Indent with spaces, never tabs (see internal/database's tab check).

CREATE INDEX `idx_execution_waits_execution_id` ON `execution_waits` (`execution_id`);

DROP INDEX `idx_executions_discard_after`;

CREATE INDEX `idx_executions_discard_due` ON `executions` (`discard_after`, `id`) WHERE `discard_after` IS NOT NULL;
