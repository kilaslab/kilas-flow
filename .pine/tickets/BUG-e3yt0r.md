---
id: BUG-e3yt0r
title: A failed PGVector insert leaves documents that the next run doubles
status: done
priority: medium
created: "2027-01-01T18:17:07Z"
updated: "2027-01-01T18:17:09Z"
---

# Description

The PGVector store (a customer's own PostgreSQL) inserts documents one by one. If one fails, for a repeated id or a vector of another size, the ones before it are stored, the step fails, and running it again stores them a second time.

# Expected

Either all documents of the step are stored or none, and the error names the one that failed.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestVectorStorePGVectorInsertsAndSearchesOnLivePostgres` (needs KILASFLOW_TEST_POSTGRES_DSN and the vector extension; run without the extension on a stand-in type)

# Related Files
- nodes/pgvector_customer.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `b1245117` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `b1245117` — fix(nodes): the PGVector store inserts all documents or none
