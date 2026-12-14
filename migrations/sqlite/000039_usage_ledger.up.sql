-- The usage ledger: what each tenant ran, per UTC day, kept apart from the
-- executions so that retention and deletion do not erase what was billed.
--
-- A host that sells KilasFlow to its own customers charges them for runs and
-- for model tokens. Counting the executions table cannot answer that:
-- execution.retention deletes old rows, a user can delete a run, and a
-- tenant's history is the very thing a busy host prunes first. So every
-- execution adds itself to these rows once, in the same transaction that
-- makes it terminal, and nothing else ever writes them.
--
-- usage_days is keyed by day, trigger and final status, so a host can bill
-- succeeded runs only, or webhook runs only, without another table.
-- duration_ms is wall time from queueing to the terminal write, so it
-- includes time spent queued and time spent waiting on a person or a timer.
--
-- usage_model_days is keyed by day and model name and sums what each model
-- call reported in the node's call log. Providers that report no usage add
-- calls with zero tokens.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

-- executions is left unquoted on purpose: the migration runner prefixes every
-- quoted identifier that names a table, and executions is one.
CREATE TABLE `usage_days` (
  `tenant_id` text NOT NULL,
  `day` text NOT NULL,
  `trigger` text NOT NULL,
  `status` text NOT NULL,
  executions integer NOT NULL DEFAULT 0,
  `duration_ms` integer NOT NULL DEFAULT 0,
  `node_runs` integer NOT NULL DEFAULT 0,
  PRIMARY KEY (`tenant_id`, `day`, `trigger`, `status`)
);

CREATE TABLE `usage_model_days` (
  `tenant_id` text NOT NULL,
  `day` text NOT NULL,
  `model` text NOT NULL,
  `calls` integer NOT NULL DEFAULT 0,
  `prompt_tokens` integer NOT NULL DEFAULT 0,
  `completion_tokens` integer NOT NULL DEFAULT 0,
  `total_tokens` integer NOT NULL DEFAULT 0,
  PRIMARY KEY (`tenant_id`, `day`, `model`)
);
