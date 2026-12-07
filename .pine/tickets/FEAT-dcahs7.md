---
id: FEAT-dcahs7
title: Embedded users can connect a credential (Google included) without the dashboard
status: todo
priority: high
labels:
    - embedding
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p2
created: "2026-12-07T05:18:57Z"
updated: "2026-12-07T07:57:33Z"
---

# Problem

An embed session cannot create, test or edit a credential (`internal/api/middleware/scope.go`, the credential routes are refused to every embed scope). A user of a host product who builds a workflow in the embedded editor cannot connect a Google account for Google Sheets, or add an API key for an HTTP Request node. The host must create each credential with the tenant key, on a page of its own, and then mint the session again with `allow`.

Found on 2026-12-07 in the MitraChat gap analysis (EPIC-g2xm4b). The storyboard shows "Connect Google" inside the node settings (FEAT-35bf3e, scenario R).

# Decision needed

Select one path:

1. A host-run connect flow: document the pattern (the host page creates the credential, starts `POST /credentials/{id}/oauth/start`, mints the session again) and add the SDK helpers and a `credential-needed` message from the editor to the host page.
2. A confined in-embed flow: a new scope (for example `credential:create`) that lets a session create a credential of an allowed type, with `allowedDomains` forced by the type.

# Acceptance Criteria

- [ ] The path is selected and written in the embedding guide.
- [ ] An embedded user can connect a Google account and select the credential on a Google Sheets node with no visit to the KilasFlow dashboard.
- [ ] A credential made this way is in the confinement of the session that follows.
- [ ] A test covers a session of tenant A that cannot see or attach a credential of tenant B.

# Related Files
- internal/api/middleware/scope.go
- internal/api/handlers/oauth.go
- docs/src/content/docs/guides/embedding.md

# Dogfood 2026-12-07 (EPIC-vyjv20)

Seen by use: the node settings show a Credential block and a "Test" button even for a host-provisioned credential. FEAT-vyh8r4 hides that block when exactly one allowed credential exists, and needs the "no credential" message to the host page that this ticket defines. FEAT-kcdrcy (create a credential in the node settings, dashboard) is the related non-embed work. Phase p2: the pilot uses only the MitraChat credential, which the host provisions.
