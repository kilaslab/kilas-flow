-- Reverse of 000036_node_run_ai_log.up.sql.
--
-- Dropping the column takes the stored call logs with it. Nothing else holds
-- them: the live events are never persisted, so a rollback costs an execution
-- read later the model and tool calls its AI nodes made, and changes no
-- workflow document, item or node output.

ALTER TABLE `execution_node_runs` DROP COLUMN `ai_log`;
