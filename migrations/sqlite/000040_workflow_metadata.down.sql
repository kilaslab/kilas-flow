-- Reverse of 000040_workflow_metadata.up.sql. Dropping the table drops every
-- workflow's host metadata with it: unlike workflow_tags it is not an index
-- that a document can rebuild, so a host that needs it back writes it again.

DROP INDEX IF EXISTS `idx_workflow_metadata_key_value`;
DROP TABLE IF EXISTS `workflow_metadata`;
