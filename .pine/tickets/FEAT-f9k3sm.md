---
id: FEAT-f9k3sm
title: 'API endpoints can run in memory and be recorded after they answer'
status: done
priority: high
labels:
    - engine
    - performance
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:30:00Z"
---

# Description

A request to an API Endpoint cost about 55 SQL statements in six transactions
before the workflow did anything: the queue insert, the wake-ups, several claims,
a write for each step and the settlement. That is what survives a crash, and it is
most of the time a small endpoint takes. An author who does not need that for an
endpoint can now give it up, for that endpoint alone.

# Acceptance Criteria
- [x] *Execution* on the API Endpoint node: Durable (default) or Fast, with what Fast gives up said on the node.
- [x] A fast run answers and is stored exactly as a durable one is: compared whole on SQLite and PostgreSQL.
- [x] Authentication, validation, rate limits, replay guard, the tenant's concurrency, node limits, egress policy and the sandbox are the same code path.
- [x] Overload: bounded places, tenants in turn, 503 with Retry-After, nothing run.
- [x] Records are batched; a database that is away or slow holds new requests back and drops nothing.
- [x] A stop finishes or cancels the runs and writes them; a kill loses the requests in flight, stores no half run, and the next boot is clean (tested on the real binary).
- [x] A caller that hangs up or is timed out does not stop the run.
- [x] A workflow with a node that parks its run cannot be activated with Fast.

# Decisions
- **Not a second engine**: the same runner, nodes and record shapes; only the queue and the writes around them differ.
- **Back-pressure and not loss**: with 10,000 runs or 64 MB waiting to be written, a finished run keeps its place, so requests are refused instead of records dropped.
- **Routes, variables, credentials and compiled workflows are remembered for up to 2 seconds**, read again behind the caller's back.
- **A process without workers queues**: it is the split deployment's API process, which has no place to run nodes.
- **Not live**: the run has no row until it ends, so there is nothing to follow or cancel.
