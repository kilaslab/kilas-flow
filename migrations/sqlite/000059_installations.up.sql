-- Whether this server asks for a sign-in, when auth.enabled leaves that to it.
-- The PostgreSQL half of 000059 carries the full rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `installations` (
  `id` integer NOT NULL,
  `sign_in` text NOT NULL,
  `setup_code` text NOT NULL DEFAULT "",
  `session_key` text NOT NULL DEFAULT "",
  `used` numeric NOT NULL DEFAULT false,
  `created_at` datetime NOT NULL,
  `updated_at` datetime NOT NULL,
  PRIMARY KEY (`id`)
);

INSERT INTO `installations` (`id`, `sign_in`, `created_at`, `updated_at`)
  SELECT 1, CASE
    WHEN EXISTS (SELECT 1 FROM `users`)
      OR EXISTS (SELECT 1 FROM `api_keys` WHERE `last_used_at` IS NOT NULL)
    THEN 'required'
    WHEN EXISTS (SELECT 1 FROM `tenants` WHERE `id` = 'operator')
      OR EXISTS (SELECT 1 FROM `api_keys`)
      OR EXISTS (SELECT 1 FROM `workflows`)
      OR EXISTS (SELECT 1 FROM `credentials`)
    THEN 'open' ELSE 'setup' END, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP;
