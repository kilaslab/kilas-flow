-- Signing in to /mcp from an app, such as Claude or ChatGPT (mcp.oauth). The
-- PostgreSQL half of 000068 carries the full rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `oauth_clients` (
  `id` text NOT NULL,
  `name` text NOT NULL,
  `redirect_uris` text NOT NULL,
  `created_at` datetime NOT NULL,
  `approved_at` datetime,
  PRIMARY KEY (`id`)
);

CREATE INDEX `idx_oauth_clients_approved` ON `oauth_clients`(`approved_at`, `created_at`);

CREATE TABLE `oauth_requests` (
  `id_hash` text NOT NULL,
  `client_id` text NOT NULL,
  `client_name` text NOT NULL,
  `redirect_uri` text NOT NULL,
  `state` text NOT NULL,
  `challenge` text NOT NULL,
  `resource` text NOT NULL,
  `scopes` text NOT NULL,
  `asked_by` text NOT NULL,
  `created_at` datetime NOT NULL,
  `expires_at` datetime NOT NULL,
  PRIMARY KEY (`id_hash`)
);

CREATE INDEX `idx_oauth_requests_expires_at` ON `oauth_requests`(`expires_at`);

CREATE TABLE `oauth_grants` (
  `id` text NOT NULL,
  `tenant_id` text NOT NULL,
  `user_id` text NOT NULL,
  `user_version` text NOT NULL,
  `client_id` text NOT NULL,
  `client_name` text NOT NULL,
  `redirect_uri` text NOT NULL,
  `resource` text NOT NULL,
  `scopes` text NOT NULL,
  `code_hash` text NOT NULL,
  `challenge` text NOT NULL,
  `code_expires_at` datetime NOT NULL,
  `code_used_at` datetime,
  `family_hash` text,
  `generation` integer NOT NULL DEFAULT 0,
  `rotated_at` datetime,
  `created_at` datetime NOT NULL,
  `last_used_at` datetime,
  `expires_at` datetime NOT NULL,
  `revoked_at` datetime,
  PRIMARY KEY (`id`)
);

CREATE UNIQUE INDEX `uidx_oauth_grants_code` ON `oauth_grants`(`code_hash`);
CREATE UNIQUE INDEX `uidx_oauth_grants_family` ON `oauth_grants`(`family_hash`);
CREATE INDEX `idx_oauth_grants_tenant` ON `oauth_grants`(`tenant_id`);
CREATE INDEX `idx_oauth_grants_expires_at` ON `oauth_grants`(`expires_at`);

CREATE TABLE `oauth_tokens` (
  `token_hash` text NOT NULL,
  `tenant_id` text NOT NULL,
  `grant_id` text NOT NULL,
  `kind` text NOT NULL,
  `generation` integer NOT NULL,
  `created_at` datetime NOT NULL,
  `expires_at` datetime NOT NULL,
  PRIMARY KEY (`token_hash`)
);

CREATE INDEX `idx_oauth_tokens_grant` ON `oauth_tokens`(`grant_id`);
CREATE INDEX `idx_oauth_tokens_tenant` ON `oauth_tokens`(`tenant_id`);
CREATE INDEX `idx_oauth_tokens_expires_at` ON `oauth_tokens`(`expires_at`);
