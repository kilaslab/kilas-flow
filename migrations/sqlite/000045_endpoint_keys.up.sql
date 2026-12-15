-- Keys a tenant hands the callers of its own API (the API Endpoint node's
-- apiKey authentication). Only a SHA-256 of the secret half is kept; the
-- prefix is the public handle a presented key is looked up by, unique across
-- every tenant so a lookup needs no tenant guess. endpoints is a JSON list of
-- "METHOD /v1/path" the key may call, empty for every endpoint of the tenant.
-- rate_limit_per_minute is the key's own allowance, 0 for none.
CREATE TABLE `endpoint_keys` (
  `id` text NOT NULL PRIMARY KEY,
  `tenant_id` text NOT NULL,
  `name` text NOT NULL,
  `prefix` text NOT NULL,
  `hash` text NOT NULL,
  `endpoints` text NOT NULL DEFAULT "[]",
  `rate_limit_per_minute` integer NOT NULL DEFAULT 0,
  `created_at` datetime NOT NULL
);
CREATE UNIQUE INDEX `uidx_endpoint_keys_prefix` ON `endpoint_keys` (`prefix`);
CREATE INDEX `idx_endpoint_keys_tenant` ON `endpoint_keys` (`tenant_id`);
