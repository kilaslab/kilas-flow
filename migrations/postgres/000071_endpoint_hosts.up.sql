-- The host a workspace's API endpoints are served at, such as api.acme.com,
-- besides /endpoints/<handle> on the instance.
--
-- The host is the key: a request names a host, and the host names one
-- workspace. It is stored lower-case with no port, as it is compared. A
-- workspace has at most one, so tenant_id is unique too, and clearing the host
-- deletes the row.
-- Indent with spaces, never tabs (see internal/database's tab check).

CREATE TABLE "endpoint_hosts" (
  "host" varchar(253) NOT NULL PRIMARY KEY,
  "tenant_id" varchar(64) NOT NULL,
  "created_at" timestamptz NOT NULL
);
CREATE UNIQUE INDEX "uidx_endpoint_hosts_tenant" ON "endpoint_hosts" ("tenant_id");
