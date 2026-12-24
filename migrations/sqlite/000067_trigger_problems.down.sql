-- Reverse of 000067_trigger_problems.up.sql: what the columns say is told anew.

ALTER TABLE `poll_cursors` DROP COLUMN `retry_soon`;
ALTER TABLE `poll_cursors` DROP COLUMN `connected_at`;
ALTER TABLE `poll_cursors` DROP COLUMN `problem_since`;
ALTER TABLE `poll_cursors` DROP COLUMN `problem`;
