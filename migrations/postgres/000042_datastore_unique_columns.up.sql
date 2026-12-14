-- Unique columns on data tables (FEAT-z90r5a, first slice): a column can hold
-- each value at most once, so a row keyed by a host's own field (an email, an
-- external id) can be upserted in one statement instead of read-then-written.
--
-- The catalogue records the choice; the guarantee itself is a unique index on
-- the physical table, named from the table's surrogate and the column's
-- position (PhysicalIndexName), never from the column's name. Existing columns
-- start not unique, so every table keeps the meaning it had.

ALTER TABLE "datastore_columns" ADD COLUMN "is_unique" boolean NOT NULL DEFAULT false;
