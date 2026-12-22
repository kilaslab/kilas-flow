-- Tools: what an active workflow with a Tool Trigger publishes to the host's
-- own agent, listed by GET /api/v1/tools and called by name through
-- POST /api/v1/tools/{name}/call.
--
-- Rows exist only while the workflow is active, like webhook bindings, and are
-- replaced in the activation's own transaction. A host calls a tool by its
-- name alone, so a name belongs to one workflow of a tenant; the unique index
-- is what holds that when two activations race.
--
-- Table and index names are quoted so database.table_prefix rewrites them.

CREATE TABLE "tool_bindings" (
  "id" bigserial,
  "tenant_id" varchar(64) NOT NULL,
  "name" varchar(64) NOT NULL,
  "description" text NOT NULL,
  "input_schema" bytea NOT NULL,
  "workflow_id" varchar(64) NOT NULL,
  "workflow_version_id" varchar(64) NOT NULL,
  "node_id" varchar(64) NOT NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);

CREATE UNIQUE INDEX "uidx_tool_bindings_name" ON "tool_bindings" ("tenant_id","name");

CREATE INDEX "idx_tool_bindings_workflow" ON "tool_bindings" ("tenant_id","workflow_id");
