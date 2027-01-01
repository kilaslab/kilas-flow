---
id: BUG-49vf3j
title: Credential update wipes the fields and domain scope the caller does not send, and create stores the bullet mask as a secret
status: done
priority: low
labels:
    - credentials
    - api
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:42:13Z"
---

# Description

- **Update drops omitted fields** (internal/repository/credentials.go:115-123). This silently clears optional secrets: jwtAuth's secret and privateKey, Google's clientSecret and refresh_token.
- **Update widens an omitted scope.** A missing `allowedDomains` becomes "unrestricted" (:140-147).
- **The docs disagree.** The OpenAPI summary says "any field sent", which implies unsent fields are kept.
- **Create stores the mask.** It stores the bullet placeholder literally as the secret.
- **The mask shows for unset fields.** `Redacted` shows bullets for optional secrets that were never set.

# Acceptance Criteria
- [x] An omitted secret field and an omitted `allowedDomains` (nil) are kept; an explicit empty list clears the scope.
- [x] Create refuses the placeholder.
- [x] `Redacted` shows the mask only for fields that are set.
- [x] Tests cover each case, and the OpenAPI descriptions say what happens.

## Fix (2026-09-25)

Merged in 8ce5ea3 (branch commit 1cae734). An update merges from the whole stored payload: an omitted or placeholder field keeps its value, an explicit "" clears it; a nil `allowedDomains` keeps the scope and `[]` clears it; create refuses the placeholder (422, in the repository); which secrets are set is recorded under a reserved `$setSecrets` key lifted into `Record.SetSecrets` (never a field in the API, Resolve or `$credentials`), so only set secrets are masked; the registry refuses field keys starting with `$` or containing a comma; type is immutable on update. Tests: internal/api/credentials_update_test.go. Review: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (3):
  - `8ce5ea3d` — merge: credential updates keep what they leave out, unsaved tests stay on the stored target and scope, and Google Connect finishes only where it started (BUG-49vf3j, BUG-pder07, BUG-0grt9g)
  - `1cae734a` — BUG-49vf3j: a credential update keeps the fields and scope it leaves out, create refuses the placeholder, and only set secrets are masked
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
