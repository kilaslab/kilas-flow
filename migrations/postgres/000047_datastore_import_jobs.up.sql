-- Asynchronous data table imports (FEAT-6r663e): one row per import started
-- with async=true, read back by GET /datastores/{id}/rows/import/{jobId}.
--
-- The rows of the file are never stored here: the job runs in the process
-- that accepted the upload, and an import is one transaction, so a job whose
-- process stops mid-way wrote nothing. heartbeat_at is how a reader tells
-- that apart from a job still running: a running job whose heartbeat has gone
-- quiet is reported as interrupted. The success outcome is written inside the
-- import's own transaction, so "succeeded" and the rows commit together.
--
-- issues is the per-row report as JSON text, the same list a synchronous
-- import answers with. tenant_id is a real, plain column: the tenant purge
-- finds tenant-scoped tables by that column name. There is no foreign key to
-- datastores; dropping a data table deletes its jobs with it.
--
-- Table and index names are quoted so database.table_prefix rewrites them.
-- Indent with spaces, never tabs.

CREATE TABLE "datastore_import_jobs" (
    "id" VARCHAR(64) NOT NULL PRIMARY KEY,
    "tenant_id" VARCHAR(64) NOT NULL,
    "datastore_id" VARCHAR(64) NOT NULL,
    "state" VARCHAR(16) NOT NULL,
    "format" VARCHAR(16) NOT NULL,
    "upsert_on" VARCHAR(255) NOT NULL DEFAULT '',
    "records" bigint NOT NULL DEFAULT 0,
    "inserted" bigint NOT NULL DEFAULT 0,
    "updated" bigint NOT NULL DEFAULT 0,
    "skipped" bigint NOT NULL DEFAULT 0,
    "issues" TEXT,
    "error" TEXT NOT NULL DEFAULT '',
    "created_at" timestamptz NOT NULL,
    "started_at" timestamptz,
    "heartbeat_at" timestamptz,
    "finished_at" timestamptz
);

CREATE INDEX "idx_datastore_import_jobs_datastore" ON "datastore_import_jobs" ("tenant_id", "datastore_id", "created_at");
