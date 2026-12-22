-- Reverse of 000058_sweep_indexes.up.sql.

DROP INDEX "idx_executions_discard_due";

CREATE INDEX "idx_executions_discard_after" ON "executions" ("discard_after");

DROP INDEX "idx_execution_waits_execution_id";
