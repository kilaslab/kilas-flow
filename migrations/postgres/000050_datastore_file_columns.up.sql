-- File columns in data tables (FEAT-27g2za). A file column's type is the
-- text "file" in datastore_columns.type, and its cells are TEXT in the
-- physical table holding the file's metadata as JSON; the bytes live in the
-- binary store, under the table's own directory. The one thing the catalogue
-- gains is the column's allow-list of media types: JSON text, NULL when the
-- column takes any type. Every existing column has none.

ALTER TABLE "datastore_columns" ADD COLUMN "accept_types" text;
