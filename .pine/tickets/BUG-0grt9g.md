---
id: BUG-0grt9g
title: 'Google OAuth connect: the state is not bound to the browser that started it, and there is no PKCE and no single use'
status: done
priority: medium
labels:
    - security
    - credentials
    - oauth
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T13:42:13Z"
---

# Description

`SignOAuthState` (internal/credentials/oauth.go:84-99) HMACs only `{tenantId, credentialId, origin, exp}`, and the callback (internal/api/handlers/oauth.go:128-178) needs no session or cookie.

**Exploit:** an attacker in tenant A starts a connect on their own credential and sends the authorize URL to a victim. The victim consents to the platform app, which asks for gmail.modify or drive, and the victim's tokens are stored in the attacker's credential. The state can also be replayed for 10 minutes, and there is no PKCE.

# Acceptance Criteria
- [x] Start sets a random nonce as a SameSite=Lax HttpOnly cookie, and the nonce is carried inside the signed state. The callback verifies it.
- [x] A state is single-use.
- [x] PKCE (S256) is used.
- [x] Tests cover a callback from another browser, a replay, and a missing verifier.

## Fix (2026-09-25)

Merged in 8ce5ea3 (branch commit 3adcc48). Start sets a per-flow nonce cookie (HttpOnly, SameSite=Lax, Path = callback path, Secure on https, 10 min); the signed state carries SHA-256(nonce); the callback requires the cookie and clears it; a state without a nonce is refused. PKCE S256 with verifier = HMAC(server key, label + nonce), so nothing is stored between start and callback. Single use across replicas via the idempotency_keys table (`ConsumeOnce`, key unclaimable through the header), consumed before the code exchange. No migration. Tests: internal/api/oauth_test.go (fake Google enforcing PKCE, another browser, replay, missing verifier, replay on a second replica), e2e google-oauth.spec.ts. Review: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (3):
  - `8ce5ea3d` — merge: credential updates keep what they leave out, unsaved tests stay on the stored target and scope, and Google Connect finishes only where it started (BUG-49vf3j, BUG-pder07, BUG-0grt9g)
  - `3adcc48e` — BUG-0grt9g: Google Connect completes only in the browser that started it, only once, and only with its PKCE verifier
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
