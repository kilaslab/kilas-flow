-- Reverse of 000050_datastore_file_columns.up.sql. The catalogue forgets the
-- allow-lists. A file column itself stays in the catalogue, as the types
-- 000048 introduced do, and its files stay in the binary store: drop file
-- columns (which removes their files) before running this down migration
-- against a build that does not know the type.

ALTER TABLE `datastore_columns` DROP COLUMN `accept_types`;
