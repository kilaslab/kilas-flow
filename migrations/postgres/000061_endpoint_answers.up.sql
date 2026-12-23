-- What an API endpoint answered a request that carried an Idempotency-Key, so
-- that the same request sent again gets that answer instead of a second run.
--
-- A row begins as a claim: the key, the request and the run it is to start,
-- "pending:" in front of the run's ID until the run is stored. The transaction
-- that stores the run takes the mark off, so of any number of requests with one
-- key one has a run, whichever server process they reach, and a process that
-- dies before it leaves a claim that expires within seconds. The answer is
-- added when the caller gets it. status_code 0 is a run that has not answered
-- yet, or whose answer was too large to keep: it is read from the run then.
--
-- "key_hash" is a digest over the tenant, the endpoint, the caller and the key,
-- and the raw key is stored nowhere. An answer may hold what the run's own
-- record only shows redacted, such as a token the workflow handed out, so
-- nothing but the endpoint itself reads this table.
--
-- "cookies_hash" is a digest over the cookies of a request to an endpoint without
-- authentication, whose workflow may tell its callers apart by them. It is not
-- part of the key: cookies change between a request and its retry, and that must
-- not make the workflow run twice.
--
-- "tenant_id" is spelled and typed as in every tenant-scoped table: the tenant
-- purge finds tables by that column.
--
-- CREATE TABLE is written without IF NOT EXISTS on purpose, as in 000015.

CREATE TABLE "endpoint_answers" (
  "key_hash" varchar(64) NOT NULL,
  "tenant_id" varchar(64) NOT NULL,
  "request_hash" varchar(64) NOT NULL,
  "cookies_hash" varchar(64) NOT NULL,
  "execution_id" varchar(64) NOT NULL,
  "status_code" bigint NOT NULL DEFAULT 0,
  "headers" bytea,
  "body" bytea,
  "created_at" timestamptz NOT NULL,
  "expires_at" timestamptz NOT NULL,
  PRIMARY KEY ("key_hash")
);

CREATE INDEX IF NOT EXISTS "idx_endpoint_answers_tenant" ON "endpoint_answers" ("tenant_id");

CREATE INDEX IF NOT EXISTS "idx_endpoint_answers_expires_at" ON "endpoint_answers" ("expires_at");
