-- An index of the waits that are still open, for the look that settles those
-- whose time is over.
--
-- The index on expires_at holds the finished ones too, and those stay as long
-- as their run does. So each look read every wait there ever was, from the
-- oldest on. After a start, with the file not in the cache yet, that took
-- minutes on a slow disk, and the write-ahead log could not start over
-- meanwhile.
-- Indent with spaces, never tabs (see internal/database's tab check).

CREATE INDEX `idx_execution_waits_open` ON `execution_waits` (`expires_at`, `id`) WHERE `consumed_at` IS NULL;
