-- Reverse of 000051_queued_tenant_index.up.sql. Claims go back to grouping
-- every queued row for the fair-claiming pick.

DROP INDEX IF EXISTS "idx_executions_queued_tenant";
