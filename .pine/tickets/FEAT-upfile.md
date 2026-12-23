---
id: FEAT-upfile
title: 'API Endpoint and Webhook: a file in a request is a file in the workflow'
status: done
priority: high
labels:
    - api-endpoints
    - webhooks
    - n8n-import
created: "2026-12-23T15:55:00Z"
updated: "2026-12-23T16:55:00Z"
---

# Description

A file sent to an endpoint arrived as base64 text in `body`. It counted against the
1 MiB of any other body, was stored in the database with the run, and no node could
read it before Convert to File had made a file of it.

# Acceptance Criteria
- [x] API Endpoint: each file of a form is a binary property named after its field, a body that is a file is `data`, and `body` keeps name, type and size.
- [x] Webhook has the same behind *Receive Files*, off for saved workflows. An import from n8n turns it on, and an export leaves it out.
- [x] `webhook.max_upload_bytes`, enforced while reading. Files go to binary storage as they arrive; a signed request is held in memory, bounded in size and number.
- [x] Nothing is stored for a caller who is turned away before the body matters. What is refused later, cut short, stopped or left by its caller is deleted, and a crash leaves it to the sweep.
- [x] The files belong to the run: its deletion takes them, a retry copies them, a second worker reads the same ones.
- [x] An upload has to keep arriving, and how many arrive at once is bounded for the process, a workspace and an address.
- [x] Body Schema takes `format: binary` with a size, and OpenAPI describes it as `multipart/form-data`.

# Decisions
- **A request with files is always queued.** A run in this process has no record until it has an effect, and files are found by a record. Its latency is the queue's, at a fast endpoint too.
- **Names are n8n's**: the field, numbered from 0 when it came more than once. `binaryKey` in `body` says which property holds a file, so nobody has to derive it.
- **CSV and other text stays text** as a whole body, as in n8n. As a form field it is a file, and so is any body an endpoint declares as `format: binary`.
- **Silence ends an upload after 30 seconds, and so does an average under 16 KiB a second.** The time counts from the first byte asked for, so a slow line has as long as its bytes earn it, up to 30 minutes.
- **The body schema needs the last byte**, so files are stored for a moment before a request that fails it is refused, and deleted before the answer.
- **The type is not sniffed.** It is the caller's word, and what serves a file already treats it so.

# Evidence
- `internal/webhook/endpoint_upload_test.go` and `upload_internal_test.go`, on SQLite and PostgreSQL, also with `-race`.
- The binary with curl: a 600 MB upload left the server's peak memory where it was, 75 MB. SIGTERM during an upload answered 503 and left nothing; after `kill -9` the next start deleted the files.

# Not done
- The Form trigger still hands its files over in base64.
- The editor's sample request is JSON, so a test from the canvas has no file. A request to the active endpoint does.
