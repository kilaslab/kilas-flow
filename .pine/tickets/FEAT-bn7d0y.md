---
id: FEAT-bn7d0y
title: 'Production deployment next to MitraChat: PostgreSQL, authentication on, one tenant for each organisation'
status: todo
priority: high
labels:
    - operate
    - saas
    - mitrachat
deps:
    - FEAT-na9vdc
parent: EPIC-g2xm4b
phase: p1
created: "2026-12-06T16:14:21Z"
updated: "2026-12-07T07:57:33Z"
---

# Description

KilasFlow must run next to MitraChat in production before an organisation can use it. MitraChat runs on PostgreSQL with Docker Compose and Caddy. Define and prove the deployment.

# Acceptance Criteria

- [ ] KilasFlow runs from the released image on PostgreSQL with `auth.enabled` on and an encryption key set.
- [ ] The MitraChat backend creates one KilasFlow tenant for each organisation and stores the tenant key. The provisioning is idempotent.
- [ ] The embedded editor works across the two origins in production (cookies, CSP, frame-ancestors).
- [ ] Backup and restore of the KilasFlow database is tested one time.
- [ ] An upgrade from one released version to the next is tested one time.
- [ ] The operate documentation records each step that was not documented before.

# Related Files
- compose.yaml
- compose.postgres.yaml
- docs/src/content/docs/operate/

# Findings 2026-12-06 (read from both repositories, not run)

- Each product blocks private addresses on outbound calls. MitraChat `safeFetch` (`apps/server/lib/ssrf-guard`) refuses a private address with `private_address`. KilasFlow `internal/safehttp` does the same.
- If the two run on one Docker network, MitraChat external tools cannot call a KilasFlow webhook, and KilasFlow nodes cannot call the MitraChat API.
- KilasFlow side: add the MitraChat API to `outbound.allowed_private_endpoints`. MitraChat side: give KilasFlow a public hostname, or add an allow entry in MitraChat. Decide which and add it to the acceptance criteria.
