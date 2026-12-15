-- Reverse of 000044_api_endpoints.up.sql. Endpoint bindings become plain
-- bindings with no public address until the workflow is activated again.

DROP TABLE IF EXISTS "endpoint_handles";
DROP INDEX IF EXISTS "uidx_webhook_bindings_api";
ALTER TABLE "webhook_bindings" DROP COLUMN "api_key";
ALTER TABLE "webhook_bindings" DROP COLUMN "api_pattern";
ALTER TABLE "webhook_bindings" DROP COLUMN "api_version";
