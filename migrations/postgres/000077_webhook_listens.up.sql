-- A webhook trigger that waits for one real request while its workflow is being
-- built and is not active.
--
-- The editor, the API or an agent opens a window of a few minutes on a route.
-- The first request that the trigger accepts in that window is kept in "item",
-- with its secrets withheld as the API withholds them, and starts no run. Any
-- server process may hold the request and any other may be asked for it, so the
-- window is a row and not a process's memory.
--
-- "route" is unique: a trigger waits for one request at a time, and a new window
-- replaces the last. "expires_at" ends the window and, once a request is there,
-- the time it is kept. "files" counts the files the request had, which are not
-- kept.
--
-- "tenant_id" is spelled and typed as in every tenant-scoped table: the tenant
-- purge finds tables by that column.
--
-- CREATE TABLE is written without IF NOT EXISTS on purpose, as in 000015.

CREATE TABLE "webhook_listens" (
  "id" bigserial PRIMARY KEY,
  "tenant_id" varchar(64) NOT NULL,
  "workflow_id" varchar(64) NOT NULL,
  "node_id" varchar(64) NOT NULL,
  "route" varchar(64) NOT NULL,
  "item" bytea,
  "files" bigint NOT NULL DEFAULT 0,
  "received_at" timestamptz,
  "expires_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS "uidx_webhook_listens_route" ON "webhook_listens" ("route");

CREATE INDEX IF NOT EXISTS "idx_webhook_listens_tenant" ON "webhook_listens" ("tenant_id");

CREATE INDEX IF NOT EXISTS "idx_webhook_listens_expires_at" ON "webhook_listens" ("expires_at");
