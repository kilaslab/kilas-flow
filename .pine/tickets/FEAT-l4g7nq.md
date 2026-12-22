---
id: FEAT-l4g7nq
title: 'Password hashing, JWT signing and a Redis guard as nodes'
status: done
priority: high
labels:
    - nodes
    - security
created: "2026-12-22T15:40:00Z"
updated: "2026-12-22T16:30:00Z"
---

# Description

Building a small SaaS backend out of workflows, a login needed two Code nodes: one
for scrypt and one that signed a JWT by hand with a secret from a variable, while
the credential that verifies tokens could not sign them. A lock in Redis needed a
Code node as well.

# Acceptance Criteria
- [x] Crypto hashes a password with Argon2id and checks Argon2id and bcrypt hashes. A missing user costs as much time as a wrong password. What a stored hash may cost to check is bounded, and so is how many are worked on at once.
- [x] A JWT node signs, verifies and decodes with the `jwtAuth` credential. Only the credential's own algorithm is accepted. Errors repeat neither the token nor the secret.
- [x] Redis Set stores only if the key is missing, or only if it exists, in one command, and says which.
- [x] An export to n8n says what does not carry over.
- [x] A failed SQL statement says which rule it broke (`code`, `constraint`, `column`), so a duplicate can be told from an outage.
- [x] A guide builds sign up, log in and a protected endpoint.

# Decisions
- **n8n's JWT node is not mapped on import yet**: its claims are laid out differently. It arrives as the unsupported placeholder, as before.
