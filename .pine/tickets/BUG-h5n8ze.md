---
id: BUG-h5n8ze
title: Requests under way get a 503 when their workflow is published
status: done
priority: high
labels:
    - webhooks
    - engine
created: "2027-01-01T09:20:00Z"
updated: "2027-01-01T09:35:00Z"
---

# Description

A request is matched to the active version when it arrives. Published a moment later, the new version has the older one refused when its run is to be stored, and the caller was told to try again. With a few requests at a time, each publish turned some of them away.

# Acceptance Criteria
- [x] A request whose run has changed nothing yet is run on the version that replaced its own, by the server itself
- [x] Nothing that acts runs twice, and only the run that went on is recorded
- [x] A run that is stored ends on the version it began with, as before
- [x] The same holds for requests that are queued, that carry an Idempotency-Key, that bring files, for webhooks and for MCP
- [x] Where the trigger's own settings changed, the request has to pass them anew, so its caller is still told to come back

# Related Files
internal/webhook/published.go
internal/webhook/fast.go
