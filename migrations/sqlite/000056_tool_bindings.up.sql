-- Tools: what an active workflow with a Tool Trigger publishes to the host's
-- own agent. The PostgreSQL half of 000056 carries the full rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `tool_bindings` (
  `id` integer PRIMARY KEY AUTOINCREMENT,
  `tenant_id` text NOT NULL,
  `name` text NOT NULL,
  `description` text NOT NULL,
  `input_schema` blob NOT NULL,
  `workflow_id` text NOT NULL,
  `workflow_version_id` text NOT NULL,
  `node_id` text NOT NULL,
  `created_at` datetime NOT NULL
);

CREATE UNIQUE INDEX `uidx_tool_bindings_name` ON `tool_bindings`(`tenant_id`,`name`);

CREATE INDEX `idx_tool_bindings_workflow` ON `tool_bindings`(`tenant_id`,`workflow_id`);
