-- Staging: a second side of a workflow, served beside the published one.
--
-- It is a row of workflows with its own revisions, runs and bindings, so what
-- is kept by workflow is kept apart. staging_of names the workflow it belongs
-- to and is NULL on every other row. staging_version_id is the revision of that
-- workflow it was made from, which promoting it publishes and which history
-- pruning leaves alone.
--
-- An endpoint is unique for each side, so a workflow answers the same path on
-- both. The staging handle is not derived from the other: an endpoint without
-- authentication is open to whoever knows its address. A key opens one side.
--
-- A run that staging starts of another workflow is marked, so that what the
-- whole workspace shares by name, an event channel, stays on that side.
-- Indent with spaces, never tabs (see internal/database's tab check).

ALTER TABLE `workflows` ADD COLUMN `staging_of` text;
ALTER TABLE `workflows` ADD COLUMN `staging_version_id` text;
CREATE UNIQUE INDEX `uidx_workflows_staging_of` ON `workflows` (`staging_of`) WHERE `staging_of` IS NOT NULL;

ALTER TABLE `webhook_bindings` ADD COLUMN `staging` numeric NOT NULL DEFAULT false;
DROP INDEX `uidx_webhook_bindings_api`;
CREATE UNIQUE INDEX `uidx_webhook_bindings_api` ON `webhook_bindings` (`tenant_id`, `method`, `api_key`, `staging`) WHERE `api_key` <> '';

ALTER TABLE `endpoint_handles` ADD COLUMN `staging_handle` text;
CREATE UNIQUE INDEX `uidx_endpoint_handles_staging` ON `endpoint_handles` (`staging_handle`) WHERE `staging_handle` IS NOT NULL;

ALTER TABLE `endpoint_keys` ADD COLUMN `staging` numeric NOT NULL DEFAULT false;

ALTER TABLE `execution_plans` ADD COLUMN `from_staging` numeric NOT NULL DEFAULT false;
