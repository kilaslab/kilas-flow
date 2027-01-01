-- When a workspace's DNS record for its host was found. A host without one is
-- served for the server's own workspace only.
ALTER TABLE "endpoint_hosts" ADD COLUMN "proven_at" timestamptz NULL;
