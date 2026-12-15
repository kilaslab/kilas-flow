-- Column constraints on data tables (FEAT-z90r5a): required, default, the
-- allowed values of an options column, and the table a reference column
-- points into. The new column types themselves need nothing here: a column's
-- type is the text in datastore_columns.type, and the physical table gains
-- its storage type when the column is added.
--
-- Every existing column starts optional, with no default, no options and no
-- reference, so every table keeps exactly the meaning it had. default_value
-- and allowed_values are JSON text, NULL when the column has none.

ALTER TABLE "datastore_columns" ADD COLUMN "is_required" boolean NOT NULL DEFAULT false;
ALTER TABLE "datastore_columns" ADD COLUMN "default_value" text;
ALTER TABLE "datastore_columns" ADD COLUMN "allowed_values" text;
ALTER TABLE "datastore_columns" ADD COLUMN "reference_datastore_id" varchar(64) NOT NULL DEFAULT '';

-- Dropping a data table asks which columns point into it, so that question
-- is an index lookup rather than a scan of every tenant's columns. A table id
-- is unique across tenants, so the id alone is selective; leaving tenant_id
-- out keeps this migration independent of the one that added that column.
CREATE INDEX "idx_datastore_columns_reference" ON "datastore_columns" ("reference_datastore_id");
