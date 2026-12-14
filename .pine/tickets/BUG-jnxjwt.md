---
id: BUG-jnxjwt
title: 'Web client joins a repeated workflow metadata filter with commas'
status: done
priority: medium
labels:
    - embedding
    - web
parent: EPIC-7c3ry9
created: "2026-12-14T18:07:21Z"
updated: "2026-12-14T18:40:00Z"
---
# Description

`GET /api/v1/workflows?metadata=key=value` takes the parameter more than once (every pair must match). The generated web client (orval) serialises an array query parameter as one comma-joined value, so `metadata=a=1,b=2` reaches the server as a single pair whose value is `1,b=2`. The host SDK and raw HTTP are unaffected; only a web screen that filters by more than one metadata pair would get the wrong answer. No screen does that yet.

# Acceptance Criteria
- [x] The web client sends one `metadata=` per pair (orval `paramsSerializer` or an override for this operation).
- [x] A web unit test pins two pairs reaching the server as two parameters.

# Notes

Found while landing host metadata (PR #79, FEAT-7t0xks AC1).

Done 2026-12-14: the cause was the spec, not orval's serialiser. huma writes a slice query parameter as `type: ["array", "null"]` and orval only treats `type: "array"` as an array, so it ignored `explode: true`. `web/scripts/generate-api-client.mjs` now drops the meaningless `null` member from query-parameter array types in the copy it hands orval; the published spec is unchanged. Only `metadata` is exploded, so it is the only call whose URL changed.
