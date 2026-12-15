-- API endpoints (kilasflow.apiEndpoint): a webhook binding that is served at
-- /endpoints/<handle>/<version>/<path> with its path matched as a pattern.
--
-- The endpoint lives on the binding rather than in a table of its own, so the
-- activation transaction that writes, replaces and removes bindings keeps the
-- endpoint consistent with no second write to forget. api_key is the pattern
-- with parameter names erased (/v1/users/:): unique per tenant and method,
-- so /v1/users/:id and /v1/users/:userId in two workflows of one tenant are a
-- refused activation rather than two endpoints answering the same request.
-- Plain webhooks leave all three columns empty and the partial index ignores
-- them.

ALTER TABLE "webhook_bindings" ADD COLUMN "api_version" varchar(16) NOT NULL DEFAULT '';
ALTER TABLE "webhook_bindings" ADD COLUMN "api_pattern" varchar(255) NOT NULL DEFAULT '';
ALTER TABLE "webhook_bindings" ADD COLUMN "api_key" varchar(255) NOT NULL DEFAULT '';
CREATE UNIQUE INDEX "uidx_webhook_bindings_api" ON "webhook_bindings" ("tenant_id", "method", "api_key") WHERE "api_key" <> '';

-- The handle a tenant's endpoints are served under. Minted once, the first
-- time it is asked for, and never changed: it is in every URL a caller holds.
-- It is not the tenant id, because a host's tenant ids are the host's own.
CREATE TABLE "endpoint_handles" (
  "tenant_id" varchar(64) NOT NULL PRIMARY KEY,
  "handle" varchar(32) NOT NULL,
  "created_at" timestamptz NOT NULL
);
CREATE UNIQUE INDEX "uidx_endpoint_handles_handle" ON "endpoint_handles" ("handle");
