-- An index of the waits that are still open, for the look that settles those
-- whose time is over.
--
-- The index on expires_at holds the finished ones too, and those stay as long
-- as their run does. So each look read every wait there ever was, from the
-- oldest on.

CREATE INDEX "idx_execution_waits_open" ON "execution_waits" ("expires_at", "id") WHERE "consumed_at" IS NULL;
