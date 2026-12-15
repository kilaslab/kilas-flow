-- One row for each request an API endpoint answered: when, which route, the
-- status it got and how long it took, the key prefix it called with and the
-- run it started. It is what the endpoint monitoring view and its stats read.
--
-- No request or response body, header, query or path value is kept: a row
-- says that a route was called and how it went, never what was sent. The
-- pattern is the route's own (/v1/users/:id), not the path the caller asked
-- for. Rows older than the retention window are deleted by a sweeper.
CREATE TABLE "endpoint_requests" (
  "id" bigserial,
  "tenant_id" varchar(64) NOT NULL,
  "workflow_id" varchar(64) NOT NULL,
  "workflow_version_id" varchar(64) NOT NULL DEFAULT '',
  "node_id" varchar(64) NOT NULL,
  "method" varchar(16) NOT NULL,
  "pattern" varchar(255) NOT NULL,
  "status" integer NOT NULL,
  "duration_ms" bigint NOT NULL,
  "key_prefix" varchar(32) NOT NULL DEFAULT '',
  "execution_id" varchar(64) NOT NULL DEFAULT '',
  "requested_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);

CREATE INDEX "idx_endpoint_requests_tenant_time" ON "endpoint_requests" ("tenant_id","requested_at");
CREATE INDEX "idx_endpoint_requests_time" ON "endpoint_requests" ("requested_at");
