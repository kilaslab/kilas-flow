-- Reverse of audit_actor_meta.up.sql. The reports go with the columns; the
-- rows they were recorded on stay.

ALTER TABLE "credential_events" DROP COLUMN "actor_meta";

ALTER TABLE "workflow_publish_events" DROP COLUMN "actor_meta";
