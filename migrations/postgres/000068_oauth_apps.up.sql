-- Signing in to /mcp from an app, such as Claude or ChatGPT (mcp.oauth).
--
-- Four tables, because the four live differently. An app registers itself
-- before anybody has signed in, so "oauth_clients" and "oauth_requests" belong
-- to no tenant and hold nothing of one. "oauth_grants" is what a person said
-- yes to: which app, in which workspace, and what it may do. "oauth_tokens" is
-- what the app holds because of it.
--
-- No secret is stored: an authorization code, a token and the name of a request
-- are 32 random bytes each (a refresh token is twice that), and what is kept is
-- their SHA-256.
--
-- "asked_by" is the account or the network a request came from. It decides whose
-- requests give way when too many wait, and goes with the request, after ten
-- minutes at most.
--
-- A grant is one row from the moment somebody allows it. "code_used_at" is null
-- until the app has come for its first token; the hash of the code stays, so a
-- code that turns up twice is known and ends the grant. "generation" counts the
-- refresh tokens that followed each other: one older than the grant's was used
-- before. Only the last few of those keep a row in "oauth_tokens". All of them
-- share a part, their family, and "family_hash" is its SHA-256: a refresh token
-- of the family that has no row was used before too. "user_version" is the
-- fingerprint a browser session carries too, so a changed password or a disabled
-- account ends both the same way.
--
-- "tenant_id" is spelled and typed as in every tenant-scoped table: the tenant
-- purge finds tables by that column. There is no foreign key: a grant whose
-- account or tenant is gone admits nobody, and the sweep deletes it.
--
-- CREATE TABLE is written without IF NOT EXISTS on purpose, as in 000015.

CREATE TABLE "oauth_clients" (
  "id" varchar(64) NOT NULL,
  "name" varchar(255) NOT NULL,
  "redirect_uris" text NOT NULL,
  "created_at" timestamptz NOT NULL,
  "approved_at" timestamptz,
  PRIMARY KEY ("id")
);

CREATE INDEX "idx_oauth_clients_approved" ON "oauth_clients" ("approved_at", "created_at");

CREATE TABLE "oauth_requests" (
  "id_hash" varchar(64) NOT NULL,
  "client_id" varchar(1024) NOT NULL,
  "client_name" varchar(255) NOT NULL,
  "redirect_uri" varchar(1024) NOT NULL,
  "state" text NOT NULL,
  "challenge" varchar(64) NOT NULL,
  "resource" varchar(1024) NOT NULL,
  "scopes" varchar(255) NOT NULL,
  "asked_by" varchar(128) NOT NULL,
  "created_at" timestamptz NOT NULL,
  "expires_at" timestamptz NOT NULL,
  PRIMARY KEY ("id_hash")
);

CREATE INDEX "idx_oauth_requests_expires_at" ON "oauth_requests" ("expires_at");

CREATE TABLE "oauth_grants" (
  "id" varchar(64) NOT NULL,
  "tenant_id" varchar(64) NOT NULL,
  "user_id" varchar(64) NOT NULL,
  "user_version" varchar(64) NOT NULL,
  "client_id" varchar(1024) NOT NULL,
  "client_name" varchar(255) NOT NULL,
  "redirect_uri" varchar(1024) NOT NULL,
  "resource" varchar(1024) NOT NULL,
  "scopes" varchar(255) NOT NULL,
  "code_hash" varchar(64) NOT NULL,
  "challenge" varchar(64) NOT NULL,
  "code_expires_at" timestamptz NOT NULL,
  "code_used_at" timestamptz,
  "family_hash" varchar(64),
  "generation" bigint NOT NULL DEFAULT 0,
  "rotated_at" timestamptz,
  "created_at" timestamptz NOT NULL,
  "last_used_at" timestamptz,
  "expires_at" timestamptz NOT NULL,
  "revoked_at" timestamptz,
  PRIMARY KEY ("id")
);

CREATE UNIQUE INDEX "uidx_oauth_grants_code" ON "oauth_grants" ("code_hash");
CREATE UNIQUE INDEX "uidx_oauth_grants_family" ON "oauth_grants" ("family_hash");
CREATE INDEX "idx_oauth_grants_tenant" ON "oauth_grants" ("tenant_id");
CREATE INDEX "idx_oauth_grants_expires_at" ON "oauth_grants" ("expires_at");

CREATE TABLE "oauth_tokens" (
  "token_hash" varchar(64) NOT NULL,
  "tenant_id" varchar(64) NOT NULL,
  "grant_id" varchar(64) NOT NULL,
  "kind" varchar(16) NOT NULL,
  "generation" bigint NOT NULL,
  "created_at" timestamptz NOT NULL,
  "expires_at" timestamptz NOT NULL,
  PRIMARY KEY ("token_hash")
);

CREATE INDEX "idx_oauth_tokens_grant" ON "oauth_tokens" ("grant_id");
CREATE INDEX "idx_oauth_tokens_tenant" ON "oauth_tokens" ("tenant_id");
CREATE INDEX "idx_oauth_tokens_expires_at" ON "oauth_tokens" ("expires_at");
