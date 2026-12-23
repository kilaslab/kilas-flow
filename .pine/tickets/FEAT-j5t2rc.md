---
id: FEAT-j5t2rc
title: 'A webhook runs in the process that took it'
status: done
priority: high
labels:
    - engine
    - performance
created: "2026-12-23T03:50:00Z"
updated: "2026-12-23T03:50:00Z"
---

# Description

FEAT-n4k8vz gave API endpoints a run in the process that takes the request. Webhooks still passed the queue, with its 38 statements a run.

# Acceptance Criteria
- [x] A webhook that answers Immediately is stored, running and under a lease, before it is acknowledged; when it cannot be stored its sender gets 503 with Retry-After and nothing runs
- [x] It takes a free place only, and is queued without waiting otherwise
- [x] A webhook that answers from its run behaves as an automatic endpoint
- [x] Forms, streams, signed and named deliveries, tenants with a cap and workflows that may wait are queued as before
- [x] Tested on SQLite and PostgreSQL
