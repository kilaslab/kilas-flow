-- Reverse of 000074_workflow_staging.up.sql. Without the columns nothing tells a
-- staging side from a workflow, so it is switched off and deleted as a workflow
-- is: its runs stay, and it answers nowhere. Its keys would open production.

ALTER TABLE "execution_plans" DROP COLUMN "from_staging";

DELETE FROM "endpoint_keys" WHERE "staging";
ALTER TABLE "endpoint_keys" DROP COLUMN "staging";

DROP INDEX "uidx_endpoint_handles_staging";
ALTER TABLE "endpoint_handles" DROP COLUMN "staging_handle";

DELETE FROM "webhook_bindings" WHERE "staging";
DROP INDEX "uidx_webhook_bindings_api";
CREATE UNIQUE INDEX "uidx_webhook_bindings_api" ON "webhook_bindings" ("tenant_id", "method", "api_key") WHERE "api_key" <> '';
ALTER TABLE "webhook_bindings" DROP COLUMN "staging";

UPDATE "workflows" SET "active" = false, "deleted_at" = CURRENT_TIMESTAMP WHERE "staging_of" IS NOT NULL AND "deleted_at" IS NULL;
DROP INDEX "uidx_workflows_staging_of";
ALTER TABLE "workflows" DROP COLUMN "staging_version_id";
ALTER TABLE "workflows" DROP COLUMN "staging_of";
