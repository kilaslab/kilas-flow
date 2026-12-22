-- Reverse of usage_day_shares.up.sql. Nothing that was metered is lost: the
-- shares are added to the rows they belong to.

INSERT INTO "usage_days" ("tenant_id", "day", "trigger", "status", executions, "duration_ms", "node_runs")
SELECT "tenant_id", "day", "trigger", "status", SUM(executions), SUM("duration_ms"), SUM("node_runs")
FROM "usage_day_shares"
GROUP BY "tenant_id", "day", "trigger", "status"
ON CONFLICT ("tenant_id", "day", "trigger", "status") DO UPDATE SET
  executions = "usage_days".executions + excluded.executions,
  "duration_ms" = "usage_days"."duration_ms" + excluded."duration_ms",
  "node_runs" = "usage_days"."node_runs" + excluded."node_runs";

DROP TABLE IF EXISTS "usage_day_shares";
