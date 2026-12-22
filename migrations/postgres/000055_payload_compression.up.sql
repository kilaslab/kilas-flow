-- Compress execution payloads with lz4 instead of pglz, PostgreSQL's default.
--
-- A run stores each node's input and output, so a run over a large body writes
-- it several times, and compressing those with pglz was most of what such a run
-- cost the database. lz4 takes a fraction of the time for about the same size.
--
-- Only values written from now on: this changes a column's setting, touches no
-- row and takes its lock for a moment. PostgreSQL reads both forms in one
-- column.
--
-- A server that has no lz4 (before version 14, or built without it) keeps pglz.
-- That is why the statements are strings in a DO block with a handler: the
-- setting is worth having, and never worth refusing to start for. Table names
-- are quoted so database.table_prefix rewrites them.

DO '
BEGIN
  EXECUTE ''ALTER TABLE "executions" ALTER COLUMN "input" SET COMPRESSION lz4, ALTER COLUMN "output" SET COMPRESSION lz4, ALTER COLUMN "error" SET COMPRESSION lz4'';
  EXECUTE ''ALTER TABLE "execution_node_runs" ALTER COLUMN "input" SET COMPRESSION lz4, ALTER COLUMN "output" SET COMPRESSION lz4, ALTER COLUMN "error" SET COMPRESSION lz4, ALTER COLUMN "response" SET COMPRESSION lz4, ALTER COLUMN "console" SET COMPRESSION lz4, ALTER COLUMN "ai_log" SET COMPRESSION lz4'';
  EXECUTE ''ALTER TABLE "execution_waits" ALTER COLUMN "checkpoint" SET COMPRESSION lz4, ALTER COLUMN "resume_output" SET COMPRESSION lz4'';
EXCEPTION WHEN syntax_error OR feature_not_supported OR invalid_parameter_value THEN
  RAISE NOTICE ''execution payloads stay compressed with pglz: %'', SQLERRM;
END';
