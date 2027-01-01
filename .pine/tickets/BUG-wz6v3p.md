---
id: BUG-wz6v3p
title: An Hmac without a secret succeeds with an empty key
status: done
priority: medium
created: "2027-01-01T20:24:05Z"
updated: "2027-01-01T20:34:32Z"
---

# Description

A Crypto step with the action Hmac and an empty secret, or an expression that came to nothing, gave a digest that looks like any other. Whoever knows the text can compute it, so a check of a signature lets everyone in.

# Acceptance Criteria

- [x] `TestCryptoHmacNeedsASecret`: refused when it is saved, and stops the run when an expression gives nothing
- [x] A step saved with 0.1.0 goes on

# Related Files
- nodes/crypto.go

## Work Evidence

Recorded from commits by `pine close --evidence --commit` on 2027-01-01.

- Commits (1):
  - `366ed2be` — fix(nodes): an Hmac needs a secret
- Files changed:

```
366ed2be8 fix(nodes): an Hmac needs a secret

 .pine/tickets/BUG-wz6v3p.md | 20 ++++++++++++++++++++
 nodes/crypto.go             | 22 +++++++++++++++++++++-
 nodes/crypto_test.go        | 39 +++++++++++++++++++++++++++++++++++++++
 3 files changed, 80 insertions(+), 1 deletion(-)
```
