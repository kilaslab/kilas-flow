-- A webhook trigger that waits for one real request while its workflow is being
-- built and is not active. The PostgreSQL half of 000077 carries the full
-- rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `webhook_listens` (
  `id` integer PRIMARY KEY AUTOINCREMENT,
  `tenant_id` text NOT NULL,
  `workflow_id` text NOT NULL,
  `node_id` text NOT NULL,
  `route` text NOT NULL,
  `item` blob,
  `files` integer NOT NULL DEFAULT 0,
  `received_at` datetime,
  `expires_at` datetime NOT NULL,
  `created_at` datetime NOT NULL
);

CREATE UNIQUE INDEX `uidx_webhook_listens_route` ON `webhook_listens`(`route`);

CREATE INDEX `idx_webhook_listens_tenant` ON `webhook_listens`(`tenant_id`);

CREATE INDEX `idx_webhook_listens_expires_at` ON `webhook_listens`(`expires_at`);
