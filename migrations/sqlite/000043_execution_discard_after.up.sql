-- When a finished run that its workflow's settings say not to keep is deleted
-- (FEAT-5xp08w: saveDataSuccessExecution, saveDataErrorExecution and
-- saveManualExecutions).
--
-- A run is never deleted the moment it ends. The CLI's `run --wait`, the
-- editor's run view and a webhook answering from another process all read the
-- finished execution after it is terminal, so the worker stamps the time it
-- may go (finished plus a grace period) and a sweep deletes it then, through
-- the same row removal retention and a caller's delete use. NULL is every
-- other run, which is kept until retention or a person removes it.
--
-- The index serves that sweep, which asks only for rows past their time.
-- Indent with spaces, never tabs (see internal/database's tab check).

ALTER TABLE `executions` ADD COLUMN `discard_after` datetime;

CREATE INDEX `idx_executions_discard_after` ON `executions`(`discard_after`);
