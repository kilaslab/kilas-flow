-- Vector documents stored as plain bytes: the table the SQLite vector store
-- reads and writes. The SQLite half of 000035 carries the full rationale.
--
-- A PostgreSQL install does not use this table: its documents live in the
-- pgvector tables of 000006, which stay the indexed scale path. The table
-- ships here anyway because both dialects carry every migration version and
-- the same set of tenant-scoped tables, so the tenant purge covers one list.
-- It uses no extension and no vector type, so it applies on a PostgreSQL
-- without pgvector too.

CREATE TABLE "vector_store_documents" (
  "tenant_id" varchar(64) NOT NULL,
  "collection_id" varchar(64) NOT NULL,
  "id" varchar(255) NOT NULL,
  "content" text NOT NULL,
  "metadata" text NOT NULL,
  "embedding" bytea NOT NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("tenant_id", "collection_id", "id")
);
