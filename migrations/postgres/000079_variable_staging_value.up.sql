-- What a run on staging reads in place of a variable's value. Empty is none, and
-- staging then reads the value production reads.

ALTER TABLE "variables" ADD COLUMN "staging_value" text NOT NULL DEFAULT '';
