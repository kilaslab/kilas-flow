-- Reverse of 000071_endpoint_hosts.up.sql. Every workspace is served at its
-- handle, and at the instance's API host for the one it serves, again.

DROP TABLE IF EXISTS `endpoint_hosts`;
