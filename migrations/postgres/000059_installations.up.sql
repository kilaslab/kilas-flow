-- Whether this server asks for a sign-in, when auth.enabled leaves that to it.
--
-- One row, written here and nowhere else, so what a server is gets decided in
-- the same transaction that records this migration: a crash before it leaves
-- the question open, a second server starting at the same moment waits for the
-- answer, and a restored backup brings its own.
--
--   setup     nobody owns this server yet, and it answers nobody until somebody does
--   open      it was in use without a sign-in before this table existed
--   required  it has an owner
--
-- A server that asked for a sign-in before must not open because the setting
-- that said so is missing at the first start after the upgrade. Two things show
-- that it did: an account, which only the bootstrap settings and, with sign-in
-- on, the operator key could create; and an API key with a last use, which was
-- written only where a request had to authenticate. auth.enabled=false still
-- wins over what is written here.
--
-- The 'operator' tenant is what tells a used database from a new one. The
-- server has written that row on every start since before 0.1.0, and no
-- migration writes it, so it is there exactly when a server has run here. The
-- other tables cover a database from before that row existed.
--
-- "used" marks a server that has run with sign-in switched off since this table
-- existed: it still has no owner, and it is not a new one any more.
--
-- Table and index names are quoted so database.table_prefix rewrites them.

CREATE TABLE "installations" (
  "id" bigint NOT NULL,
  "sign_in" varchar(16) NOT NULL,
  "setup_code" varchar(64) NOT NULL DEFAULT '',
  "session_key" varchar(64) NOT NULL DEFAULT '',
  "used" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);

INSERT INTO "installations" ("id", "sign_in", "created_at", "updated_at")
  SELECT 1, CASE
    WHEN EXISTS (SELECT 1 FROM "users")
      OR EXISTS (SELECT 1 FROM "api_keys" WHERE "last_used_at" IS NOT NULL)
    THEN 'required'
    WHEN EXISTS (SELECT 1 FROM "tenants" WHERE "id" = 'operator')
      OR EXISTS (SELECT 1 FROM "api_keys")
      OR EXISTS (SELECT 1 FROM "workflows")
      OR EXISTS (SELECT 1 FROM "credentials")
    THEN 'open' ELSE 'setup' END, now(), now();
