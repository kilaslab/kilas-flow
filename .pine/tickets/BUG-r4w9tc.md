---
id: BUG-r4w9tc
title: Another server refuses an endpoint's requests for a second after a publish
status: done
priority: high
labels:
    - webhooks
created: "2027-01-01T10:40:00Z"
updated: "2027-01-01T10:55:00Z"
---

# Description

A server remembers the routes of its endpoints for a second. A publish on another server that changes the API Endpoint node's own settings left every request there with a 503 until the routes were read again.

# Acceptance Criteria
- [x] The first request that meets a replaced route has the routes read again, so the next ones go to the new version
- [x] The same holds with an Idempotency-Key and when the workflow is switched off
- [x] A request whose trigger did not change still goes on by itself

# Related Files
internal/webhook/published.go
