---
name: kilasflow-embedding
description: Use when a host SaaS integrates KilasFlow — minting embed sessions for the iframe editor, mapping customers onto tenants, provisioning tenant users and keys, white-labelling the editor, or deleting a tenant. Triggers on "embed", "tenant", "iframe", "API key", "branding", "multi-tenant".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow tenant list
  - kilasflow tenant get
  - kilasflow tenant users
  - kilasflow tenant delete
  - kilasflow tenant create
  - kilasflow tenant update
  - kilasflow tenant usage
  - kilasflow tenant create-key
  - kilasflow tenant users create
  - kilasflow tenant users disable
  - kilasflow tenant users enable
  - kilasflow tenant users set-password
  - kilasflow api-key list
  - kilasflow api-key create
  - kilasflow api-key revoke
  - kilasflow embed create-session
  - kilasflow auth whoami
  - kilasflow context
  - kilasflow api
kilasflow_operations:
  - create-tenant
  - update-tenant
  - get-tenant-usage
  - list-tenants
  - get-tenant
  - list-tenant-users
  - create-tenant-user
  - set-tenant-user-password
  - enable-tenant-user
  - disable-tenant-user
  - create-api-key
  - list-api-keys
  - revoke-api-key
  - create-tenant-api-key
  - create-embed-session
  - create-stream-ticket
  - stream-execution-events
  - delete-tenant
  - get-me
kilasflow_nodes: []
kilasflow_expression_roots: []
kilasflow_not_shipped:
  - 'No Go library: embedding is the embed session handshake, the iframe editor and the tenant-realm reads, never an import'
---

## Non-negotiables

1. The tenant comes from the credential, never from the request. `create-embed-session` binds the session to the tenant of the caller that minted it, and the resolver prefers an embed session over an API key because it is the narrower authority of the two (docs: concepts/tenancy-and-embedding). Minting with the wrong customer's client is a cross-tenant grant that no browser-side check can undo.
2. The origin is a server-side constant, never a value reflected from a request header. Matching is exact `scheme://host[:port]` with no wildcard and no suffix match, the mint origin must appear in `embed.allowed_origins` — an empty list allows nothing — and the request's own `Origin` is re-checked on every request afterwards.
3. Authentication is what makes a tenant real. On a server that asks nobody to sign in (`auth.enabled: false`, or one from before 0.2.0 without an owner account), every unauthenticated caller resolves to the single tenant named `default`; one key per customer therefore requires a server with an owner or with `auth.enabled: true`, and a deployment that skips it has partitioning conventions instead of isolation (docs: concepts/tenancy-and-embedding).
4. Deletion is irreversible and operator-only: `delete-tenant` removes everything the tenant owns — including its datastores' physical tables and its payload files — with no export first, no soft delete and no undo. Confirm with the user before it, and never reach for it as a cleanup step.

## Strong defaults

- Start from the validated example: `kilasflow skills show kilasflow-embedding --reference EXAMPLE.md` is the smallest workflow an embed session can be minted for, and says which scopes the host grants on purpose.
- Provision a customer with the operator's guarded verbs, in this order: the tenant row, `kilasflow tenant create <tenantId> --name <name> --yes` (`create-tenant`; a duplicate id is `409`), its first account, `kilasflow tenant users create <tenantId> --file account.json --yes` (`create-tenant-user`, whose document is `{email, name, password}`), then a key for the host's backend, `kilasflow tenant create-key <tenantId> --label <label> --yes` (`create-tenant-api-key`, which mints on another tenant's behalf and prints the key once). A host's own backend calls the same operations over HTTP. Tenant rows are operator-managed: there is no self-service signup (docs: guides/embedding).
- One key per customer, held by your backend and never by a page. `kilasflow api-key create --label <label> --yes` (`create-api-key`) mints a key for the calling tenant and returns the whole credential exactly once — the server keeps only a hash — `kilasflow api-key list` (`list-api-keys`) reads one page without any secret, and `kilasflow api-key revoke <keyId> --yes` (`revoke-api-key`) stops one immediately and permanently.
- Account lifecycle is four guarded operator verbs on one tenant's accounts: `kilasflow tenant users create` (`create-tenant-user`) makes an account that can sign in immediately, `kilasflow tenant users disable <tenantId> <userId> --yes` (`disable-tenant-user`) stops it signing in from the next request while keeping the row so the workflows it authored still have a name, `kilasflow tenant users enable` (`enable-tenant-user`) clears that marker so it signs in again with its existing password, and `kilasflow tenant users set-password <tenantId> <userId> --file password.json --yes` (`set-tenant-user-password`) is the operator's reset — the old password stops working at once. A password is read from `--file` and has no flag, so it stays out of shell history; as an MCP tool, pass `file` rather than the inline `document` to keep it out of the transcript.
- A key can be narrowed instead of tenant-wide: the `scopes` vocabulary an embed session uses except `workflow:publish` (with `workflow:activate` it switches only the workflows made with that key, or the one it is bound to), an optional `workflowId` binding, and an optional `expiresAt`. A workflow binding without scopes is refused, because a tenant-wide key is not narrowed.
- Verify which tenant a configured credential acts as with `kilasflow auth whoami`, which is the `get-me` operation and prints `tenantId`, `kind`, `label`, `keyId` and `userId`. Begin a session with `kilasflow context`, one read-only call covering the server, the identity, workflows, datastores and node types.
- The operator's view of the deployment is four read-only verbs, each requiring an operator credential: `kilasflow tenant usage <id>` (`get-tenant-usage`, what a customer used over a range of days, for billing), `kilasflow tenant list` (`list-tenants`), `kilasflow tenant get <id>` (`get-tenant`) and `kilasflow tenant users <id>` (`list-tenant-users`, whose projection carries no password hash). `kilasflow tenant update <id> --settings '<json>' --yes` (`update-tenant`) changes a customer's limits as a merge patch, where `null` removes a setting. Offboarding is `kilasflow tenant delete <id> --yes`. A customer's own key gets the refusal as exit 3 with `error.code = "scope_denied"`, never a quietly filtered listing.
- Mint the editor session from the host's backend; to try one from a shell, `kilasflow embed create-session --file session.json --yes` (`create-embed-session`), guarded because it mints a token, which `--quiet` prints alone. The body names exactly one subject — `workflowId`, `datastoreId` or `workspace` — plus `scopes`, the exact `origin`, and optionally `ttlSeconds` and `branding`. The response carries the token, where to load the iframe, its expiry, the granted scopes, the origin and the merged branding; a datastore session has an empty `embedUrl` because it has no editor to open.
- The scope vocabulary is seven values: `workflow:read`, `workflow:write`, `workflow:run`, `workflow:publish`, `workflow:activate`, `datastore:read`, `datastore:write`. A session must carry at least one, and implication runs downward only — write, run, publish and activate each imply read, datastore:write implies datastore:read. Nothing implies write, run, publish or activate, and a scope outside the vocabulary is refused at mint rather than ignored.
- Publishing and activation are three levels a host grants on purpose: `workflow:write` saves drafts and is refused a publish, `workflow:publish` pins a named revision as the version production traffic runs, and `workflow:activate` turns the workflow on and off through the same compile and `node.not_available` checks as the dashboard. Both are embed-session scopes only; a scoped API key cannot be minted with them.
- Sessions are minutes, not hours: fifteen by default (`embed.session_ttl`, env `KILASFLOW_EMBED_SESSION_TTL`), thirty maximum, `ttlSeconds` per request. A configured default outside one second to thirty minutes refuses the boot.
- Watch a run through a ticket, not a credential: mint `create-stream-ticket` after checking the execution belongs to your tenant (the server checks inside the caller's tenant too), then spend the single-use ticket as the `ticket` query parameter on `stream-execution-events` (`GET /executions/{id}/events`). A ticket names one execution and lives at most 30 seconds, because it travels in a query string and therefore lands in proxy logs.
- White-label with values, never markup: `name`, `logoUrl` (an absolute https URL), `accent`, `hideRun`, `hideSave`. The deployment's `branding.name` and `branding.logo` are defaults that the session's own values win over field by field, the merged set comes back in the mint response, and hiding a control never stops an action because the server enforces the scopes (docs: guides/embedding).
- The host shares one database rather than supplying storage: every tenant's rows live in the same tables of the same database, and isolation is a tenant scope carried by the repository call's signature rather than a separate store or an interface a host implements (docs: concepts/tenancy-and-embedding).
- Deleting a customer is one operation, and it is safe to repeat: `kilasflow tenant delete <tenantId> --yes` (`delete-tenant`) with an operator credential, a guarded verb that refuses without the flag. A repeat reports `tenantRemoved: false` with every count at zero, which is what confirms the deletion finished (docs: operate/tenant-deletion).
- Take the operator credential from the environment or a file, never as a literal argument: the CLI reads `KILASFLOW_TOKEN` or the file named by `--token-file <path>`, and `kilasflow auth login` reads the credential from stdin when the token flag's value is a bare dash, so it never lands in shell history or a process listing.

## Decision tree

```
what are you doing?
|
+-- a customer signs up
|     -> kilasflow tenant create <tenantId> --yes
|        kilasflow tenant users create <tenantId> --file account.json --yes
|        kilasflow tenant create-key <tenantId> --label <label> --yes
|        all three need the operator credential
|
+-- the end user opens the editor
|     -> create-embed-session for ONE workflow and ONE exact origin
|        hand the token to the page, not to the frame until it announces itself
|
+-- the end user must watch a run
|     -> create-stream-ticket, then spend it on stream-execution-events
|        single-use, seconds-lived, minted per connect
|
+-- the embedded surface must touch rows
|     -> a datastore session: datastore:read / datastore:write, one datastore
|
+-- the iframe never appears
|     -> no embed signing key configured, or the page's origin is not in
|        embed.allowed_origins (exact match; an empty list allows nothing)
|
+-- the editor loads but every call is refused
|     -> wrong scopes, or the session was minted with another customer's key
|
+-- which customer am I acting as?
|     -> kilasflow auth whoami, then kilasflow tenant get <id>
|
+-- a customer leaves
      -> confirm, then kilasflow tenant delete <tenantId> --yes; repeat until the counts are zero
```

## Not shipped yet

- No Go library: embedding is the embed session handshake, the iframe editor and the tenant-realm reads, never an import. A host integration talks to the HTTP API with its own client (the TypeScript SDK, `@kilaslab/flow-sdk`, and its reference host example), and there is no Go package for a host application to link against.

## Anti-patterns

- "One shared tenant is simpler" → any key in that tenant lists every workflow, resolves every credential and reads every row → one tenant per customer; that is the model the isolation tests prove (docs: guides/embedding).
- "I'll reflect the request's `Origin` header into the mint" → whoever controls that header receives your customer's token → keep the mint origin and the iframe target as backend constants, and list every framing domain in `embed.allowed_origins`.
- "Fifteen minutes is the ceiling" → the default is 15 but the hard cap is 30, and `ttlSeconds` is honoured up to it → mint again for a longer session; it is cheap and it is the re-authorization point.
- "The token can delete or import" → deletion and import are refused to an embed session at any scope, and importing creates a workflow outside its single-workflow authority; activation and deactivation need the `workflow:activate` scope on the session → those are backend-key actions, and the host grants `workflow:activate` on purpose.
- "The page can hold the key" → the browser sends an embed token, which grants strictly less and expires → mint server-side and pass only the token over postMessage.
- "The iframe is blank, so the session is bad" → the usual causes are a missing embed signing key (503) or an origin that is not exactly in the allowlist → check the two configuration keys before the session.
- "The tenant is gone, so its sessions are too" → embed sessions are stateless and keep their scopes until they expire, and can keep writing rows keyed to the deleted tenant's id until then → repeat the deletion after they lapse (docs: operate/tenant-deletion).
- "The deletion returned 200, so it finished" → steps can be reached again by a worker or a live session → send it again and require `tenantRemoved: false` with every count zero.
- "I'll implement the storage" → there is no interface to implement: every tenant shares one database and isolation is a tenant scope on every repository call → use the tenant-scoped HTTP surface.
- "`list-api-keys` is an operator operation" → it lists the calling tenant's own keys, while `create-tenant-api-key` is the operator one → do not look for a customer's keys behind an operator verb.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are creating the workflow a customer will open in the editor and need the document and the scopes the session needs for it |
| EMBED_HANDSHAKE.md | you are minting a session, wiring the iframe handshake, or debugging one that never completes, and need the token, scope, origin and message contract |
| SESSION_AUTHORITY.md | you need to know exactly what a live session may call, why a save was refused, or how the live execution stream is authorized |
