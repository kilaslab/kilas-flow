-- A second place for a day's usage while the first is taken.
--
-- Every run of a tenant adds itself to one row of usage_days as it ends, and
-- PostgreSQL holds that row until the run's transaction is on disk. So a
-- tenant's runs ended one at a time, however many workers there were: at three
-- milliseconds a disk write, about three hundred a second.
--
-- A run that finds the day's row taken adds itself to one of its shares
-- instead. A day's usage is its row plus its shares. A tenant whose runs do not
-- end at the same moment never has any.
--
-- executions is left unquoted for the reason 000039 gives.
CREATE TABLE "usage_day_shares" (
  "tenant_id" varchar(64) NOT NULL,
  "day" varchar(10) NOT NULL,
  "trigger" varchar(32) NOT NULL,
  "status" varchar(32) NOT NULL,
  "share" integer NOT NULL,
  executions bigint NOT NULL DEFAULT 0,
  "duration_ms" bigint NOT NULL DEFAULT 0,
  "node_runs" bigint NOT NULL DEFAULT 0,
  PRIMARY KEY ("tenant_id", "day", "trigger", "status", "share")
);
