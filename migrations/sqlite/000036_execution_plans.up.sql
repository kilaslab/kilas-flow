-- Execution plans: how one manual run departs from "run the revision whole"
-- (FEAT-70j6dn): a destination node, the earlier run it may reuse outputs
-- from, and the unsaved draft it runs instead of its revision. The PostgreSQL
-- half of 000036 carries the full rationale; the two dialects share the shape
-- and differ in types.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `execution_plans` (
  `execution_id` text NOT NULL,
  `tenant_id` text NOT NULL,
  `destination_node_id` text NOT NULL DEFAULT '',
  `destination_mode` text NOT NULL DEFAULT '',
  `reuse_execution_id` text NOT NULL DEFAULT '',
  `draft_definition` blob,
  PRIMARY KEY (`execution_id`)
);

CREATE INDEX `idx_execution_plans_tenant` ON `execution_plans`(`tenant_id`);
