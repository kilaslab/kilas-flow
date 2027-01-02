---
id: BUG-pder07
title: Testing an unsaved credential ignores the stored domain scope, and its one-at-a-time limit can be bypassed
status: done
priority: medium
labels:
    - security
    - credentials
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:42:13Z"
---

# Description

`TestPayload` (internal/api/handlers/credentials.go:457-489) fills the bullet placeholders from the stored secrets (`mergeStoredSecrets`), then probes with `AllowedDomains` taken from the request body, not from the stored record.

**Exploit:** send `postgres {host: attacker, password: "••••••••", credentialId}`. The stored password goes to the attacker, even when the credential is scoped to `db.corp`, and nothing is recorded.

The web UI never sends `allowedDomains` on a test (web/src/routes/(dashboard)/credentials/+page.svelte:282), so edited credentials are tested without their scope.

**Concurrency bypass:** the claim key is tenant + body `credentialId`, and the id is not validated when no placeholders are sent. Random ids therefore allow unlimited parallel probes.

# Acceptance Criteria
- [x] With `credentialId`, the stored `AllowedDomains` apply, or their intersection with the body's.
- [x] Placeholders are not merged when a host-like field (host, baseUrl, url) differs from the stored value.
- [x] `credentialId` is validated before the slot is claimed, and there is a per-tenant cap on concurrent tests.
- [x] Tests cover each case.

## Fix (2026-09-25)

Merged in 8ce5ea3 (branch commit aab0fcb; the claim merged with BUG-xpr3jj's token-owned idempotent release). `credentialId` is validated tenant-scoped and type-matched before the slot is claimed (unknown → 404, nothing dials); a placeholder is refused when host, port, baseUrl or url differ from the stored value; a test that merged a stored secret runs under the intersection of stored and body scope (`credentials.IntersectDomains`), refused when empty; a tenant runs at most 4 tests at once across both routes (429); the web form sends its scope with a test. Tests: internal/api/credentials_probe_scope_test.go. Review: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (3):
  - `8ce5ea3d` — merge: credential updates keep what they leave out, unsaved tests stay on the stored target and scope, and Google Connect finishes only where it started (BUG-49vf3j, BUG-pder07, BUG-0grt9g)
  - `aab0fcb3` — BUG-pder07: testing an unsaved edit keeps a stored secret on its stored target and scope, and a tenant runs at most four tests at once
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
