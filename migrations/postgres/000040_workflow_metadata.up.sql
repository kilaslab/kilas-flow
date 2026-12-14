-- Host metadata on workflows: the embedding host's own key/value map
-- (an external reference, a folder, a flag), set with the tenant's key and
-- filterable in the workflow list (FEAT-7t0xks).
--
-- This table is the metadata itself, not an index of something else. It is
-- not part of the workflow document because it is not the author's: a save
-- does not version it, a restore does not bring an old map back, and the
-- editor never sends it.
--
-- One row per (workflow, key) rather than a JSON column on workflows so the
-- list filter is the same plain equality on both dialects (no json_extract
-- against ->>) and can use an index: idx_workflow_metadata_key_value serves
-- "every workflow of this tenant whose folder is X", which is the query a
-- folder-scoped listing makes on every page.
--
-- meta_key and meta_value rather than key and value, which are keywords.
-- meta_key is at most 64 characters from [A-Za-z0-9_.:-] and meta_value at most
-- 512 bytes; the repository enforces both, so the index entry stays small.
--
-- tenant_id is a real, plain column: the tenant purge finds tenant-scoped
-- tables by that column name. There is no foreign key to workflows, because a
-- workflow is soft-deleted and a foreign key would never fire; the repository
-- deletes the rows with the workflow instead.
--
-- Table and index names are quoted so database.table_prefix rewrites them.
-- Indent with spaces, never tabs.

CREATE TABLE "workflow_metadata" (
    "tenant_id" VARCHAR(64) NOT NULL,
    "workflow_id" VARCHAR(64) NOT NULL,
    "meta_key" VARCHAR(64) NOT NULL,
    "meta_value" TEXT NOT NULL,
    PRIMARY KEY ("tenant_id", "workflow_id", "meta_key")
);

CREATE INDEX "idx_workflow_metadata_key_value" ON "workflow_metadata" ("tenant_id", "meta_key", "meta_value");
