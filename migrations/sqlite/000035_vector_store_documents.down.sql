-- Reverse of vector_store_documents.up.sql. The stored documents are lost with
-- the table; their collection rows in `vector_collections` stay.

DROP TABLE IF EXISTS `vector_store_documents`;
