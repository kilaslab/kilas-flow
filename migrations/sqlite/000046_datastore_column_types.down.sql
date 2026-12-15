-- Reverse of 000046_datastore_column_types.up.sql. The catalogue forgets the
-- constraints; the physical tables keep their defaults and foreign keys,
-- which hold no data of their own.

DROP INDEX IF EXISTS `idx_datastore_columns_reference`;
ALTER TABLE `datastore_columns` DROP COLUMN `reference_datastore_id`;
ALTER TABLE `datastore_columns` DROP COLUMN `allowed_values`;
ALTER TABLE `datastore_columns` DROP COLUMN `default_value`;
ALTER TABLE `datastore_columns` DROP COLUMN `is_required`;
