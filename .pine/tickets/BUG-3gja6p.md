---
id: BUG-3gja6p
title: 'Postgres Chat Memory: runs at once fail on a new table and mix up questions and answers'
status: done
priority: medium
created: "2027-01-01T17:15:22Z"
updated: "2027-01-01T17:15:22Z"
---

# Description

Postgres Chat Memory, several runs at once on a live PostgreSQL 16:

1. The first messages to a new table: 11 of 12 runs failed with `duplicate key value violates unique constraint "pg_type_typname_nsp_index"`. `CREATE TABLE IF NOT EXISTS` is no protection against itself.
2. Runs of one conversation: up to 5 of 12 questions were stored next to another run's row, so the model reads a question with the wrong answer, and a window can begin in the middle.
3. A database user who may read and write the table but not create one got `permission denied for schema public` on every message.

Cause: `postgresChatMemory.open` ran the DDL before every statement; each row draws its id on its own.

# Expected

1. and 3. The table is made only when a statement finds none, one run at a time.
2. A question and its answer are stored side by side: a write holds a transaction-level advisory lock on its conversation.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestPostgresChatMemoryTakesSeveralRunsAtOnce` (needs `KILASFLOW_TEST_POSTGRES_DSN`)

# Related Files
- nodes/chat_memory.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `3fe6f5ec` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `3fe6f5ec` — fix(nodes): Postgres Chat Memory takes several runs of a conversation at once
