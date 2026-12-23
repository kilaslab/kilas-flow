-- Reverse of 000059_installations.up.sql. An older build knows no such state:
-- without auth.enabled=true it asks nobody to sign in, whatever this said.
-- Going up again decides anew from the accounts and used keys there are then: a
-- server that was waiting for its owner comes back open.

DROP TABLE IF EXISTS `installations`;
