-- Which execution a retry was started from.
--
-- A retry used to be indistinguishable from a fresh run of the same revision:
-- nothing tied the new execution to the one it retried, so a history showed
-- two unrelated rows. retry_of holds the original's id. It is deliberately not
-- a foreign key: deleting an execution must not take its retries with it (nor
-- be refused because one exists), so the column may name a run that has since
-- been deleted.
--
-- There is no backfill. Nothing recorded the link for a retry queued before
-- this, so empty is the honest answer for every existing row.

ALTER TABLE "executions" ADD COLUMN "retry_of" varchar(64) NOT NULL DEFAULT '';
