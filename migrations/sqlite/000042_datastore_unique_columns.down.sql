-- Reverse of 000042_datastore_unique_columns.up.sql. The catalogue forgets
-- which columns were unique. The unique indexes on the physical tables are
-- left in place: they hold no data, and writes keep honouring them.

ALTER TABLE `datastore_columns` DROP COLUMN `is_unique`;
