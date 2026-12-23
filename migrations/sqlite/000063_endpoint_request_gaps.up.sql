-- How many requests of a workspace's minute an API endpoint answered that are
-- not in endpoint_requests. The PostgreSQL half carries the full rationale.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.
CREATE TABLE `endpoint_request_gaps` (
  `tenant_id` text NOT NULL,
  `minute` datetime NOT NULL,
  `requests` integer NOT NULL,
  PRIMARY KEY (`tenant_id`, `minute`)
);
