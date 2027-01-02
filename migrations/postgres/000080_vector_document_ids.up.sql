-- A document's ID belongs to its collection. It was the primary key alone, so one
-- workspace that stored "faq-1" kept every other from storing a document of that
-- name, and a second collection of its own as well. SQLite has had this key since
-- 000035.
--
-- The key begins with the columns of idx_vdocs*_lookup, which goes. An ID may be as
-- long as on SQLite (255), which changes the catalogue and rewrites no row.
--
-- Building the key reads the table once, and nobody else reads or writes it
-- meanwhile. The similarity indexes stay as they are.
--
-- IF EXISTS, because a PostgreSQL without pgvector has no such tables (000006 is
-- passed over there).

ALTER TABLE IF EXISTS "vector_documents_384"
  DROP CONSTRAINT IF EXISTS "vector_documents_384_pkey",
  ALTER COLUMN "id" TYPE varchar(255),
  ADD CONSTRAINT "vector_documents_384_pkey" PRIMARY KEY ("tenant_id", "collection_id", "id");

DROP INDEX IF EXISTS "idx_vdocs384_lookup";

ALTER TABLE IF EXISTS "vector_documents_768"
  DROP CONSTRAINT IF EXISTS "vector_documents_768_pkey",
  ALTER COLUMN "id" TYPE varchar(255),
  ADD CONSTRAINT "vector_documents_768_pkey" PRIMARY KEY ("tenant_id", "collection_id", "id");

DROP INDEX IF EXISTS "idx_vdocs768_lookup";

ALTER TABLE IF EXISTS "vector_documents_1024"
  DROP CONSTRAINT IF EXISTS "vector_documents_1024_pkey",
  ALTER COLUMN "id" TYPE varchar(255),
  ADD CONSTRAINT "vector_documents_1024_pkey" PRIMARY KEY ("tenant_id", "collection_id", "id");

DROP INDEX IF EXISTS "idx_vdocs1024_lookup";

ALTER TABLE IF EXISTS "vector_documents_1536"
  DROP CONSTRAINT IF EXISTS "vector_documents_1536_pkey",
  ALTER COLUMN "id" TYPE varchar(255),
  ADD CONSTRAINT "vector_documents_1536_pkey" PRIMARY KEY ("tenant_id", "collection_id", "id");

DROP INDEX IF EXISTS "idx_vdocs1536_lookup";
