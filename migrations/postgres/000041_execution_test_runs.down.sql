-- Reverse of 000041_execution_test_runs.up.sql. Every run loses its test mark;
-- a plan row that existed only for the mark stays, describing an ordinary run.

ALTER TABLE "execution_plans" DROP COLUMN "test";
