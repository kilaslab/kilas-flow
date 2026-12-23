---
id: FEAT-idem61
title: 'Idempotency-Key on API endpoints: a repeated request runs once and gets the first answer'
status: done
priority: high
labels:
    - api-endpoints
    - reliability
created: "2026-12-23T16:05:00Z"
updated: "2026-12-23T17:20:00Z"
---

# Description

A caller of an API endpoint that gets no answer cannot tell whether its request
ran. Until now the author of the workflow had to build the protection with a
unique column. The endpoint now takes an `Idempotency-Key` header, as the
management API does.

# Acceptance Criteria
- [x] The same request with the same key runs the workflow once and gets the first answer: status, headers, body, `Idempotent-Replayed: true`. In every response mode, also after a failed run, a deleted run or a run that was never kept.
- [x] The key with another request is a `409`; a key whose first request is running is a `409` with `Retry-After`.
- [x] A request refused before its run started has not used its key.
- [x] One caller never gets another's answer: endpoint key, token subject or credential, and tenant, are part of the key.
- [x] SQLite and PostgreSQL, several processes, equal requests at once, a crash before, during and after the run, a caller that leaves, a timeout and a shutdown.
- [x] A request without the header asks the database nothing more, and keeps the inline and fast paths.
- [x] Accept, Require and Ignore on the node; the OpenAPI document of the endpoints; the docs.

# Decisions
- **A claim like a delivery's, settled with the run.** `endpoint_answers` holds a digest of tenant, endpoint, caller and key, and the run it is to start. `QueuedClaim` settles it in the transaction that stores the run, so a claim that was lost costs another try and never a second run.
- **A key held for a run that was never queued is free after ten seconds**, instead of being taken over at once: two equal requests at one moment are then one run and a `409`, as on the management API.
- **The answer is kept before the caller gets it**, up to 1 MiB. Where there is none, it is read from the run. When that is gone too, `410`, and nothing runs again.
- **What the server says itself is not an answer.** After a `504`, or a `503` at a shutdown, the run goes on, and a retry gets what it answered.
- **A stream is kept as its end**: the `done` or `error` event. The text before it is a preview.
- **The replay guard of signed requests stands.** A signature that ran the workflow or got its answer is a duplicate from then on, and a retry is signed anew. A retry that was refused with a `409` has not used its signature up: the same bytes can come back for the answer, or run under a new key where the old one belonged to another request.
- **An open endpoint tells its callers apart by the `Authorization` header.** Its workflow may check a token itself. Cookies are no part of the caller, because they change between a request and its retry and that must not run the workflow twice: a repeat with other cookies is a `409` (`idempotency_key_other_cookies`), neither run nor answered.
- **A key stands while its run goes on**, also past `idempotency.retention`. The sweep leaves it.
- **A file that broke off is not kept**, so a retry reads it again from the run.
- **`idempotency.retention` counts for both.** One setting for how long a key is remembered.

# Not done
- No limit on the bytes of answers a tenant keeps, apart from 1 MiB for each and the retention. A sum over a tenant's rows with every request is not cheap, so it needs a counter.
- An endpoint key that is replaced between a request and its retry makes them two callers.
- A run whose process dies is taken over when its lease ends, minutes later with the default limits. Until then a retry gets the `409`.
