-- Reverse of 000059_installations.up.sql. An older build knows no such state:
-- without auth.enabled=true it asks nobody to sign in, whatever this said.

DROP TABLE IF EXISTS "installations";
