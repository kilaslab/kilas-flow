-- Reverse of 000045_endpoint_keys.up.sql. Endpoints set to apiKey refuse
-- every caller until a key is created again.

DROP TABLE IF EXISTS "endpoint_keys";
