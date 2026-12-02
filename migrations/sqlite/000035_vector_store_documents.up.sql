-- Vector documents on SQLite: what makes RAG run on the default install.
--
-- PostgreSQL keeps its documents in the pgvector tables of 000006. SQLite has
-- no vector type, so a document's embedding is stored here as a BLOB of
-- little-endian float32 values and compared in Go, one tenant's collection at
-- a time. The collection row in `vector_collections` (000006) records the
-- dimension every blob in the collection must have.
--
-- The primary key leads with the tenant and the collection, so a search reads
-- one contiguous key range and two tenants can never collide on a document id.
--
-- Indent with spaces, never tabs: SQLite stores a CREATE TABLE verbatim and
-- glebarez/sqlite's DDL parser counts a tab as a quote character.

CREATE TABLE `vector_store_documents` (
  `tenant_id` text NOT NULL,
  `collection_id` text NOT NULL,
  `id` text NOT NULL,
  `content` text NOT NULL,
  `metadata` text NOT NULL,
  `embedding` blob NOT NULL,
  `created_at` datetime NOT NULL,
  PRIMARY KEY (`tenant_id`, `collection_id`, `id`)
);
