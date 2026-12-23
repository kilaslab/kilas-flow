-- Three indexes of the run history that nothing reads, and one that held every
-- run to find the few that are being worked on.
--
-- Every stored run writes each index of its row, and every node of it writes
-- each index of its own.
--
-- Nobody looks for an execution by its lease owner or by when it was asked to
-- stop; both are read off a row that was found by its id. A node run is found
-- by its execution, whose two unique indexes already begin with it.
--
-- Only a claimed run has a lease that can expire, so that index holds only
-- those now.
-- Indent with spaces, never tabs (see internal/database's tab check).

DROP INDEX `idx_executions_lease_owner`;

DROP INDEX `idx_executions_cancellation_requested_at`;

DROP INDEX `idx_node_runs_tenant_execution`;

DROP INDEX `idx_executions_lease_expires_at`;

CREATE INDEX `idx_executions_lease_due` ON `executions` (`lease_expires_at`) WHERE `lease_expires_at` IS NOT NULL;
