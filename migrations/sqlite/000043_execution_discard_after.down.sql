-- Reverse of 000043_execution_discard_after.up.sql. SQLite refuses to drop an
-- indexed column, so the index goes first. Runs that were waiting for the
-- sweep stay as ordinary kept executions.

DROP INDEX `idx_executions_discard_after`;

ALTER TABLE `executions` DROP COLUMN `discard_after`;
