---
id: FEAT-mc6s65
title: OAuth2 credentials for Google Drive and Gmail
status: done
priority: high
labels:
    - oauth
    - google
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:47Z"
---

# Description

Drive and Gmail need OAuth2 with token refresh. Google blocks OAuth inside iframes, so Connect is `window.open` plus a top-level `/oauth/callback` that `postMessage`s the opener. Client id/secret may live on the credential (self-host) or on the platform (`KILASFLOW_GOOGLE_CLIENT_ID`).

# Acceptance Criteria
- [x] Credential types `googleDriveOAuth2Api` and `gmailOAuth2` with byte-identical n8n IDs
- [x] Default `allowedDomains` include googleapis / googleusercontent hosts
- [x] POST `/api/v1/credentials/{id}/oauth/start` returns an authorize URL; callback is `/oauth/callback`
- [x] List/Get redact access and refresh tokens; Resolve has plaintext
- [x] RefreshingCredentialStore refreshes near expiry, with platform client fallback
- [x] Credentials UI Connect button opens a popup, not an iframe

# Implementation Plan
HMAC-signed state carries tenant, credential id, CSRF origin. Token exchange hits a fake endpoint in tests.

# Notes
Embed/white-label must use the registered redirect URI. Do not combine Drive and Gmail into one `googleOAuth2` type.

# Related Files
- `internal/credentials/oauth.go`
- `internal/api/handlers/oauth.go`
- `internal/repository/refresh.go`
- `web/src/routes/(dashboard)/credentials/+page.svelte`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
