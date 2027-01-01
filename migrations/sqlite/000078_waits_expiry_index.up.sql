-- Drops the index on expires_at over all waits. Since 000070 nothing looks for
-- a wait by it: the look that settles waits goes by those that are still open.
-- Each Wait still wrote it, and with many open waits SQLite could go back to it.

DROP INDEX IF EXISTS `idx_execution_waits_expiry`;
