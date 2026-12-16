-- Reverse of 000054_execution_custom_data.up.sql. Every execution's custom data
-- goes with it; the executions themselves stay.

DROP INDEX IF EXISTS `idx_execution_custom_data_key_value`;
DROP TABLE IF EXISTS `execution_custom_data`;
