-- The value a key of a run's custom data had in the request that started the
-- run; null for a key an Execution Data node saved. The PostgreSQL half carries
-- the full rationale.
ALTER TABLE `execution_custom_data` ADD COLUMN `start_value` text;
