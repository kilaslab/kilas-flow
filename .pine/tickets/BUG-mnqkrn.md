---
id: BUG-mnqkrn
title: An n8n Crypto node that hashes a file hashes nothing after import
status: done
priority: medium
created: "2027-01-01T17:32:06Z"
updated: "2027-01-01T17:32:08Z"
---

# Description
n8n's Crypto node hashes a text or a file ("Binary File"). The importer dropped that setting without a word, and the run was green with the hash of an empty text for every item. An HMAC of version 2, whose secret n8n keeps in a credential, ran with an empty secret.

# Expected
A hash or HMAC of a file becomes a placeholder that says why. A missing secret or private key is a blocking entry of the report.

# Acceptance Criteria
- [x] `TestCryptoSaysWhatItCannotDoAsWritten`: failed before

# Related Files
- internal/interop/n8n/file_format.go
- internal/interop/n8n/file_format_import_test.go
- docs/src/content/docs/reference/n8n-nodes.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `5eab1733` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `5eab1733` — fix(n8n): a Crypto node that hashes a file says it cannot
