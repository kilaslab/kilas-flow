-- Reverse of 000047_datastore_import_jobs.up.sql. Job records are reports
-- about imports that already ran; the rows they wrote stay.

DROP INDEX IF EXISTS "idx_datastore_import_jobs_datastore";
DROP TABLE IF EXISTS "datastore_import_jobs";
