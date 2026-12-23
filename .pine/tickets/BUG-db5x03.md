---
id: BUG-db5x03
title: A database that is away is answered 404 and 401
status: done
priority: high
labels:
    - reliability
    - webhooks
    - auth
created: "2026-12-22T14:30:00Z"
updated: "2026-12-22T15:00:00Z"
---

# Description

Found by the failure scenarios (crash-database): while PostgreSQL was restarting, a webhook delivery got 404, the answer for an address that does not exist, and an API key or session got 401, as if revoked. Some senders stop after a 404, and a host drops a key after a 401.

# Acceptance Criteria
- [x] A lookup the database did not answer is 503 with Retry-After at the webhook boundary, for every address alike.
- [x] The API gate answers 503 for a key or session it could not check, admits nobody and caches nothing.
- [x] A missing record and a refused credential are answered as before.

# Implementation Plan

# Notes

repository.ErrUnavailable marks the difference. internal/endpoints/router.go still answers 404 for API endpoints; left to the thread that is changing that path.

# Related Files

# Attachments

## Progress
