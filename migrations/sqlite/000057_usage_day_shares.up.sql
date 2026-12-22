-- A second place for a day's usage while the first is taken. The PostgreSQL
-- half of 000057 carries the full rationale. SQLite has one writer, so no row
-- is ever found taken and this table stays empty.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.
CREATE TABLE `usage_day_shares` (
  `tenant_id` text NOT NULL,
  `day` text NOT NULL,
  `trigger` text NOT NULL,
  `status` text NOT NULL,
  `share` integer NOT NULL,
  executions integer NOT NULL DEFAULT 0,
  `duration_ms` integer NOT NULL DEFAULT 0,
  `node_runs` integer NOT NULL DEFAULT 0,
  PRIMARY KEY (`tenant_id`, `day`, `trigger`, `status`, `share`)
);
