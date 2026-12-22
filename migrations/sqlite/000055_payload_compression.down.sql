-- PostgreSQL stores execution payloads with lz4 from this version on (see its
-- half of this migration). SQLite does not compress values, so there is
-- nothing to change here; the version exists for both dialects so that one
-- binary is at one schema version on either.

SELECT 1;
