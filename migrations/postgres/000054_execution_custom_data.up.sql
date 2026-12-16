-- Custom execution data: the key/value pairs a workflow saves about its own
-- run with an Execution Data node (n8n's "save custom execution data"), so a
-- host can find "the run for order 1234" in history.
--
-- One row per (execution, key) rather than a JSON column on executions, for
-- the reason workflow_metadata gives: the history filter is then the same
-- plain equality on both dialects (no json_extract against ->>) and can use an
-- index. idx_execution_custom_data_key_value serves "every execution of this
-- tenant whose orderId is 1234", and covers the execution_id the listing
-- joins on, so the filter never reads a row of this table.
--
-- data_key and data_value rather than key and value, which are keywords.
-- data_key is 1 to 50 characters from [A-Za-z0-9_] and data_value at most 255
-- characters, n8n's limits; the repository enforces both, and at most ten
-- keys per execution.
--
-- The primary key leads with execution_id, because every delete of executions
-- (retention, a caller's delete, an unsaved run's discard) names them by id
-- and not by tenant. tenant_id is a real, plain column: the tenant purge finds
-- tenant-scoped tables by that column name. There is no foreign key, as for
-- execution_plans; the paths that delete executions delete these rows with
-- them.
--
-- Table and index names are quoted so database.table_prefix rewrites them.
-- Indent with spaces, never tabs.

CREATE TABLE "execution_custom_data" (
    "execution_id" VARCHAR(64) NOT NULL,
    "data_key" VARCHAR(50) NOT NULL,
    "tenant_id" VARCHAR(64) NOT NULL,
    "data_value" VARCHAR(255) NOT NULL,
    PRIMARY KEY ("execution_id", "data_key")
);

CREATE INDEX "idx_execution_custom_data_key_value" ON "execution_custom_data" ("tenant_id", "data_key", "data_value", "execution_id");
