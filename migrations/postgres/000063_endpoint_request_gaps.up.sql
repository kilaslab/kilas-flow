-- How many requests of a workspace's minute an API endpoint answered that are
-- not in endpoint_requests.
--
-- The request log is written off the request path and gives rows up when the
-- database does not keep up. Without this table its readers could not tell: the
-- list and the figures looked whole. Server processes add to one row, and the
-- log's sweeper deletes the rows with the requests of that time.
CREATE TABLE "endpoint_request_gaps" (
  "tenant_id" varchar(64) NOT NULL,
  "minute" timestamptz NOT NULL,
  "requests" bigint NOT NULL,
  PRIMARY KEY ("tenant_id", "minute")
);
