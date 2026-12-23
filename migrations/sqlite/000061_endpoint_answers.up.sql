-- What an API endpoint answered a request that carried an Idempotency-Key, so
-- that the same request sent again gets that answer instead of a second run.
-- The PostgreSQL half of 000061 carries the full rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `endpoint_answers` (
  `key_hash` text NOT NULL,
  `tenant_id` text NOT NULL,
  `request_hash` text NOT NULL,
  `cookies_hash` text NOT NULL,
  `execution_id` text NOT NULL,
  `status_code` integer NOT NULL DEFAULT 0,
  `headers` blob,
  `body` blob,
  `created_at` datetime NOT NULL,
  `expires_at` datetime NOT NULL,
  PRIMARY KEY (`key_hash`)
);

CREATE INDEX `idx_endpoint_answers_tenant` ON `endpoint_answers`(`tenant_id`);

CREATE INDEX `idx_endpoint_answers_expires_at` ON `endpoint_answers`(`expires_at`);
