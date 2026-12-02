-- Reverse of execution_retry_of.up.sql. Retries queued while the column
-- existed stay as ordinary executions; only the link to their original goes.

ALTER TABLE `executions` DROP COLUMN `retry_of`;
