---
id: FEAT-4jhtny
title: "OIDC sign-in for the operator dashboard"
status: done
priority: low
labels:
    - dropped
    - saas
    - auth
    - oidc
parent: EPIC-7c3ry9
created: "2026-09-23T02:07:00Z"
updated: "2026-12-15T07:00:00Z"
---

# Description

SaaS operator staff need access to the dashboard; end users do not.

# Acceptance Criteria
- [ ] An OIDC issuer can be configured, its claims map to the operator tenant, and the local bootstrap user keeps working.

# Implementation Plan

# Notes

Dropped 2026-12-15 by the maintainer: the operator dashboard is not the embed surface. Hosts sign their users in with their own identity provider and hand KilasFlow embed sessions, and the admin surface refuses sessions by design; OIDC for a handful of operator accounts is not worth a new dependency now.

Source: a 2026-09-23 review of a host SaaS application (a multi-tenant customer-messaging and CRM product) that plans to replace its in-house workflow engine and data tables by embedding KilasFlow. Written generically on purpose: any SaaS embedding KilasFlow hits the same gap.

## Audit 2026-09-25 (code vs ticket, main @ 17b6d38)

Valid, with a blocking constraint. No OIDC code/config; `users.password_hash` is NOT NULL (internal/repository/models.go:413).
- The operator admin surface refuses every session, even one in the operator tenant — operator API key only (internal/api/handlers/admin.go:236-242, deliberate). OIDC mapped to the operator tenant grants no provisioning access unless that rule changes; decide that first. No tenant-admin page exists in the web UI.

# Related Files

# Attachments
