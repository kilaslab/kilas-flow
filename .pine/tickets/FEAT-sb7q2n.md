---
id: FEAT-sb7q2n
title: 'Sign in to Supabase with Connect'
status: done
priority: medium
labels:
    - nodes
    - credentials
    - interop
created: "2026-12-23T16:00:00Z"
updated: "2026-12-23T16:00:00Z"
---

# Description

The Supabase node signed in only with a pasted project URL and key, and an imported node that used OAuth2 had to be changed to one. A second credential, `supabaseOAuth2Api`, connects a Supabase account; the node offers its projects and reads the chosen project's key with it.

The account's token stays with `api.supabase.com`. A scope of `*.supabase.co` was rejected, since anyone can own a project there. The key goes to the project's own address, built from a reference of 20 letters and digits. It is kept in memory for five minutes per tenant, credential, project and sign-in. No other node may sign with the account's token, because the Management API answers it with the projects' keys.

# Acceptance Criteria
- [x] Connect with PKCE and HTTP Basic; refresh under the lease, and a rotated token stored when the run is cancelled (SQLite and PostgreSQL)
- [x] Every row operation, and the agent's tool with the project fixed by the author
- [x] Key choice: `kilasflow`, `default`, the first secret key, legacy `service_role`; read again once after a 401, and a write sent again only when the gateway refused the key
- [x] A refused read of a project or its key is remembered for ten seconds, a 429 for as long as Supabase asks, so runs do not use up the account's request limit
- [x] Errors that name a paused or unseen project, a missing key and a missing permission, with no secret in them
- [x] n8n's OAuth2 node imports and exports with its project
