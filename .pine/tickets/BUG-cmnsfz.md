---
id: BUG-cmnsfz
title: Inbound webhook header auth persists the shared secret when the header has a custom name
status: done
priority: low
labels:
    - security
    - credentials
    - webhooks
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:45:28Z"
---

# Description

With a custom header name such as `X-Hook-Pass` (internal/webhook/webhook.go:647-653), the shared secret is kept in the trigger payload and shown in the execution view. Key-based redaction (internal/execution/redact.go:16-54) does not recognise the name.

# Acceptance Criteria
- [x] The configured auth header is redacted by name before the payload is stored.
- [x] A test covers it.

## Fix (2026-09-25)

Merged in 28e1da6 (branch commit 460a7e7). After a successful constant-time comparison, `authenticate` records the verified header's name; `readDelivery` stores its value as `[redacted]`; other headers are kept. Test: internal/webhook/header_auth_redaction_test.go (secret absent from the stored record, wrong secret still 401). Review: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (3):
  - `28e1da63` — merge: a secret placed in a URL stays out of error text, credentialed redirects keep to their host and scheme, and lifecycle calls apply credentials as runs do (BUG-g9zf51, BUG-asdh5q, BUG-0bzsa1, BUG-cmnsfz)
  - `460a7e7b` — BUG-cmnsfz: a header-auth trigger's verified header is stored redacted, whatever its name
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
