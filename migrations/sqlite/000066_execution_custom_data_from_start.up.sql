-- Whether a key of a run's custom data came with the request that started the
-- run, rather than from an Execution Data node. The PostgreSQL half carries the
-- full rationale.
ALTER TABLE `execution_custom_data` ADD COLUMN `from_start` numeric NOT NULL DEFAULT false;
