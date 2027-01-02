-- Fails where two collections hold a document of the same ID by now: the old key has
-- no room for both.

ALTER TABLE IF EXISTS "vector_documents_384"
  DROP CONSTRAINT IF EXISTS "vector_documents_384_pkey",
  ADD CONSTRAINT "vector_documents_384_pkey" PRIMARY KEY ("id");

ALTER TABLE IF EXISTS "vector_documents_768"
  DROP CONSTRAINT IF EXISTS "vector_documents_768_pkey",
  ADD CONSTRAINT "vector_documents_768_pkey" PRIMARY KEY ("id");

ALTER TABLE IF EXISTS "vector_documents_1024"
  DROP CONSTRAINT IF EXISTS "vector_documents_1024_pkey",
  ADD CONSTRAINT "vector_documents_1024_pkey" PRIMARY KEY ("id");

ALTER TABLE IF EXISTS "vector_documents_1536"
  DROP CONSTRAINT IF EXISTS "vector_documents_1536_pkey",
  ADD CONSTRAINT "vector_documents_1536_pkey" PRIMARY KEY ("id");
