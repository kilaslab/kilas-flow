-- Deduplication history: what a Remove Duplicates node set to "remove items
-- seen in previous executions" has already let through, so a later execution
-- of the same workflow drops it.
--
-- dedupe_keys holds one row per value let through, as a SHA-256 digest (hex)
-- of the value, never the value itself. A scope ("workflow", or "node:<id>"
-- for one node's own history) keeps only its newest rows, up to the node's
-- history size; the id orders them. The unique index is the claim: when two
-- executions see the same value at once, exactly one insert wins.
--
-- dedupe_marks holds one value per scope and kind ("incremental" or "date"):
-- the highest one let through. It moves by compare-and-swap on its value.
--
-- tenant_id is a real, plain column: the tenant purge finds tenant-scoped
-- tables by that column name. Rows go with their workflow, by the repository,
-- because a workflow is soft-deleted and a foreign key would never fire.
--
-- Table and index names are quoted so database.table_prefix rewrites them.

CREATE TABLE "dedupe_keys" (
  "id" bigserial,
  "tenant_id" VARCHAR(64) NOT NULL,
  "workflow_id" VARCHAR(64) NOT NULL,
  "scope" VARCHAR(255) NOT NULL,
  "digest" VARCHAR(64) NOT NULL,
  "created_at" TIMESTAMPTZ NOT NULL,
  PRIMARY KEY ("id")
);

CREATE UNIQUE INDEX "uidx_dedupe_keys_digest" ON "dedupe_keys" ("tenant_id", "workflow_id", "scope", "digest");
CREATE INDEX "idx_dedupe_keys_scope" ON "dedupe_keys" ("tenant_id", "workflow_id", "scope", "id");

CREATE TABLE "dedupe_marks" (
  "tenant_id" VARCHAR(64) NOT NULL,
  "workflow_id" VARCHAR(64) NOT NULL,
  "scope" VARCHAR(255) NOT NULL,
  "kind" VARCHAR(16) NOT NULL,
  "value" VARCHAR(64) NOT NULL,
  "updated_at" TIMESTAMPTZ NOT NULL,
  PRIMARY KEY ("tenant_id", "workflow_id", "scope", "kind")
);
