---
id: BUG-wfk4rw
title: Vector tables are never made when pgvector is installed after the first start
status: todo
priority: medium
created: "2027-01-01T19:35:36Z"
updated: "2027-01-01T19:35:36Z"
---

# Summary
Without the pgvector extension, migration 000006 is passed over and its version recorded. The server says "install pgvector, then restart", and so do the docs, but the restart never ran the migration: the vector tables stayed missing and every vector node failed with `relation "vector_collections" does not exist`. Same in 0.1.0.

# Fix
At the end of Migrate, a PostgreSQL that has the extension but not the tables runs the passed-over migration, and what later migrations do to its tables, in one transaction.

# Acceptance Criteria
- [x] A database migrated without the extension gets its vector tables on the first start after CREATE EXTENSION
- [x] A later start changes nothing

# Related Files
- internal/database/migrate.go — createVectorTables
- nodes/pgvector_test.go — TestVectorTablesComeWithAnExtensionInstalledLater
