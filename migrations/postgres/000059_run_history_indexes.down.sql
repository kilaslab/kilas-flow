-- Reverse of 000059_run_history_indexes.up.sql.

DROP INDEX "idx_executions_lease_due";

CREATE INDEX "idx_executions_lease_expires_at" ON "executions" ("lease_expires_at");

CREATE INDEX "idx_node_runs_tenant_execution" ON "execution_node_runs" ("tenant_id", "execution_id");

CREATE INDEX "idx_executions_cancellation_requested_at" ON "executions" ("cancellation_requested_at");

CREATE INDEX "idx_executions_lease_owner" ON "executions" ("lease_owner");
