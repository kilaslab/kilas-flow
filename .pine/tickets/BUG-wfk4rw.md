---
id: BUG-wfk4rw
title: Vector tables are never made when pgvector is installed after the first start
status: done
priority: medium
created: "2027-01-01T19:35:36Z"
updated: "2027-01-01T19:35:45Z"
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

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `1184d84a` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `acf45263` — Vector Store on PostgreSQL: an id belongs to its collection
- Files changed (base → working tree):

```
 .pine/tickets/BUG-fh5h9h.md                        |  47 +++++++++
 .pine/tickets/BUG-wfk4rw.md                        |  22 ++++
 CHANGELOG.md                                       |   7 ++
 internal/database/migrate.go                       |  47 ++++++++-
 .../postgres/000080_vector_document_ids.down.sql   |  18 ++++
 .../postgres/000080_vector_document_ids.up.sql     |  41 ++++++++
 .../sqlite/000080_vector_document_ids.down.sql     |   6 ++
 .../sqlite/000080_vector_document_ids.up.sql       |   6 ++
 nodes/pgvector_test.go                             | 113 ++++++++++++++++-----
 9 files changed, 275 insertions(+), 32 deletions(-)
```
