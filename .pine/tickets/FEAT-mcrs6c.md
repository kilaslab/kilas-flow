---
id: FEAT-mcrs6c
title: Customer PGVector node using postgres credentials
status: done
priority: high
labels:
    - rag
    - postgres
deps:
    - FEAT-yxpj0d
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:52Z"
---

# Description

n8n PGVector Vector Store talks to the customer's Postgres via the existing `postgres` credential. Table name and columns live on the node. The workflow must never `CREATE EXTENSION` or `CREATE TABLE`.

# Acceptance Criteria
- [x] `kilasflow.vectorStorePGVector` requires a `postgres` credential
- [x] Default columns match n8n/LangChain: id, text, metadata, embedding
- [x] Missing table errors name operator SQL (`CREATE EXTENSION IF NOT EXISTS vector` / `CREATE TABLE …`) and say the workflow will not run it
- [x] Unlisted private/loopback hosts are refused
- [x] Live insert+search gated on `KILASFLOW_TEST_POSTGRES_DSN`

# Implementation Plan
Reuse `sqlnode.Open` and the SQL guard. Collection is metadata, not a separate table.

# Notes
Two tenants sharing a DSN+table share vectors. Isolation is only on the internal store.

# Related Files
- `nodes/pgvector_customer.go`
- `nodes/pgvector_customer_test.go`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
