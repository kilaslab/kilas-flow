---
id: BUG-wz6v3p
title: An Hmac without a secret succeeds with an empty key
status: todo
priority: medium
created: "2027-01-01T20:24:05Z"
updated: "2027-01-01T20:24:05Z"
---

# Description

A Crypto step with the action Hmac and an empty secret, or an expression that came to nothing, gave a digest that looks like any other. Whoever knows the text can compute it, so a check of a signature lets everyone in.

# Acceptance Criteria

- [x] `TestCryptoHmacNeedsASecret`: refused when it is saved, and stops the run when an expression gives nothing
- [x] A step saved with 0.1.0 goes on

# Related Files
- nodes/crypto.go
