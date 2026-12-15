-- What the caller reported about a write, on the two audit trails that lacked it.
--
-- 000019 gave workflow_versions an actor_meta column for the skills an agent
-- listed in X-KilasFlow-Skills-Used, and nothing else: a publish, an
-- activation, an unpublish and every credential write left their audit row
-- without the report, so `--skills-used` was accepted on those verbs and then
-- dropped. This gives workflow_publish_events and credential_events the same
-- column (FEAT-0hdfzd).
--
-- bytea and nullable, exactly as workflow_versions.actor_meta is: a JSON array
-- written once and read back whole, never queried into, and NULL for every row
-- written before the column existed or by a caller that reported nothing —
-- which is the honest answer, rather than an empty array nobody wrote.
--
-- The number skips 000043 and 000044, which open branches have claimed, so the
-- three can merge in any order without renumbering. The runner applies every
-- version it has not recorded, not only those above the highest.

ALTER TABLE "workflow_publish_events" ADD COLUMN "actor_meta" bytea;

ALTER TABLE "credential_events" ADD COLUMN "actor_meta" bytea;
