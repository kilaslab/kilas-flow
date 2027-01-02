---
id: BUG-xp54fz
title: A failed insert leaves the built-in vector store half filled or empty
status: done
priority: medium
created: "2027-01-01T18:21:19Z"
updated: "2027-01-01T18:21:20Z"
---

# Description

An insert into the built-in Vector Store that fails part way:

- On PostgreSQL the documents before the failing one stay, and running the step again stores them a second time.
- With Clear store on, the collection is already deleted when the insert finds vectors of different sizes, a repeated id or a size it cannot hold. The collection is empty until an insert works.

# Expected

All documents of a step are stored or none. Clear store leaves the collection as it was when the new documents cannot be stored.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestClearStoreKeepsTheCollectionWhenTheInsertCannotWork`
- [x] `vectorStoreRoundTrip` inserts a repeated id on both databases. On PostgreSQL it needs pgvector; checked with a stand-in type

# Related Files
- nodes/pgvector.go
- nodes/vectorstore_sqlite.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `0e242848` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `0e242848` — fix(nodes): a failed insert leaves the vector store as it was
