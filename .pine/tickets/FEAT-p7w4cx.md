---
id: FEAT-p7w4cx
title: 'Database nodes keep their connections between runs, and work behind a transaction pooler'
status: done
priority: high
labels:
    - nodes
    - performance
created: "2026-12-22T14:00:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

The PostgreSQL and Redis nodes opened a connection for every node run. On an
endpoint that reads one row that was half of the time and most of the database's
work. Queries were also sent as named prepared statements, which a pooler in
transaction mode (PgBouncer, Supabase on 6543) cannot carry.

# Acceptance Criteria
- [x] Idle connections are kept for each workspace, credential values and allowed domains, with caps, an idle time and a lifetime. `sql.pool_connections: 0` is the old behaviour.
- [x] Nothing of a session reaches the next run: settings, role, advisory locks, temporary tables, prepared statements, an open transaction.
- [x] A connection the server ended while it waited is replaced and does not fail a run.
- [x] A table changed between two runs does not fail the second.
- [x] Statements go out unnamed, so a transaction pooler works.

# Decisions
- **MySQL still opens a connection for each run**: its driver has no way to reset a session.
- **Reset and not trust**: a workflow may set `app.user_id` for row-level security, so an unwiped session would be a hole.
