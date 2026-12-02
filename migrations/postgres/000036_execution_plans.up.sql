-- Execution plans: how one manual run departs from "run the revision whole"
-- (FEAT-70j6dn). A row exists only for a partial run or a run of an unsaved
-- draft; every other execution has none.
--
-- destination_node_id and destination_mode ('inclusive' or 'exclusive') are
-- the editor's "Execute step" and "execute previous nodes": only that node and
-- what it needs run. reuse_execution_id is the workflow's earlier manual run
-- whose node outputs the partial run may feed instead of executing those nodes
-- again, chosen when the run is queued. All three are empty for a draft run of
-- the whole graph.
--
-- draft_definition is the canonical JSON of a document that was never saved as
-- a revision: the editor's unsaved canvas, run as it is. It is NULL for a run
-- of a saved revision. It lives here, not on executions, because it is a whole
-- workflow document and every history listing reads the execution row. It
-- goes when its execution goes, so a draft is kept exactly as long as the run
-- it explains.
--
-- tenant_id is a real, plain column: the tenant purge finds tenant-scoped
-- tables by that column name. There is no foreign key to executions; execution
-- retention and the tenant purge delete these rows with the executions.
--
-- Table and index names are quoted so database.table_prefix rewrites them.

CREATE TABLE "execution_plans" (
  "execution_id" varchar(64) NOT NULL,
  "tenant_id" varchar(64) NOT NULL,
  "destination_node_id" varchar(64) NOT NULL DEFAULT '',
  "destination_mode" varchar(16) NOT NULL DEFAULT '',
  "reuse_execution_id" varchar(64) NOT NULL DEFAULT '',
  "draft_definition" bytea,
  PRIMARY KEY ("execution_id")
);

CREATE INDEX "idx_execution_plans_tenant" ON "execution_plans"("tenant_id");
