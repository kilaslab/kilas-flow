---
id: BUG-fh5h9h
title: 'Vector Store on PostgreSQL: an id used in one workspace is refused in every other'
status: done
priority: medium
created: "2027-01-01T19:35:36Z"
updated: "2027-01-01T19:35:45Z"
---

# Summary
On PostgreSQL the built-in Vector Store's tables (`vector_documents_384/768/1024/1536`) have the document's `id` alone as primary key. Once one workspace stored a document with the id `faq-1`, no other workspace, and no other collection of the same workspace, could store that id: the insert failed with a duplicate key and the whole step stored nothing. SQLite has had the key (tenant, collection, id) since 000035. The id was limited to 64 characters, against 255 on SQLite.

Reading or overwriting a foreign document was never possible: the insert has no conflict clause, and search and delete are bound to the workspace and the collection.

# Fix
Migration 000080 gives PostgreSQL the same key and the same length. The key replaces the lookup index on (tenant_id, collection_id). The similarity indexes and the rows stay as they are.

# Acceptance Criteria
- [x] The same id can be stored in two workspaces and in two collections, and each search and delete sees only its own
- [x] Upgrade from v0.1.0 (220,000 documents) and from 22a00c39 (55,000) keeps every row, and its lock time is measured
- [x] A PostgreSQL without pgvector still upgrades

# Related Files
- migrations/postgres/000080_vector_document_ids.up.sql — the key
- nodes/pgvector_test.go — the round trip

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `1184d84a` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `acf45263` — Vector Store on PostgreSQL: an id belongs to its collection
- Files changed (base → working tree):

```
 .pine/tickets/BUG-fh5h9h.md                        |  25 +++++
 .pine/tickets/BUG-wfk4rw.md                        |  22 ++++
 CHANGELOG.md                                       |   7 ++
 internal/database/migrate.go                       |  47 ++++++++-
 .../postgres/000080_vector_document_ids.down.sql   |  18 ++++
 .../postgres/000080_vector_document_ids.up.sql     |  41 ++++++++
 .../sqlite/000080_vector_document_ids.down.sql     |   6 ++
 .../sqlite/000080_vector_document_ids.up.sql       |   6 ++
 nodes/pgvector_test.go                             | 113 ++++++++++++++++-----
 9 files changed, 253 insertions(+), 32 deletions(-)
```
