-- Test runs (FEAT-mh4e8g): a manual run the caller marked as a test, so the
-- host APIs a workflow calls can tell an editor's trial from real traffic.
-- The mark travels on every pack request as X-KilasFlow-Execution-Test and is
-- readable as $execution.test.
--
-- It lives on execution_plans, beside the other ways a manual run departs
-- from "run the revision whole", so the execution row every history listing
-- reads stays as it was. A plan row now also exists for a test run of the
-- whole saved revision.

ALTER TABLE "execution_plans" ADD COLUMN "test" boolean NOT NULL DEFAULT false;
