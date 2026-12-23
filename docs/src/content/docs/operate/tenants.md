---
title: Tenants and API keys
description: Make a tenant for each customer, with a first user and a key that can only do what you allow.
sidebar:
  order: 5.5
---

A **tenant** is one customer in KilasFlow, with workflows, credentials, runs and
accounts of its own. If your install serves one customer, you have nothing to set
up: everything, the owner account included, belongs to a tenant named `default`.

For more than one customer:

1. You set the **operator key**, the one credential that can create tenants.
2. With it you create each tenant, its first account and its first API key.
3. Your backend keeps that API key and uses it for that customer. The key can do
   everything its tenant can, and nothing in any other tenant.

A key is shown only once, when you create it, so store it then.

## The operator credential

Tenants are operator-managed: there is no self-service signup endpoint. The
one credential that may provision customers is an API key **registered at boot,
not minted**: you generate it, put it in the environment, and the server
registers its hash on every start:

```sh
# A key in the shape the server refuses to boot without:
# kfa1_<hex prefix>_<secret>
export KILASFLOW_AUTH_OPERATOR_KEY="kfa1_$(openssl rand -hex 6)_$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')"
```

The shape is enforced: `kfa1`, then a non-empty hex prefix, then the secret
half, joined by underscores. A malformed value refuses the whole boot, not only
the registration, with
`an API key token must be shaped like kfa1_<hex prefix>_<secret>`. Minted keys
carry a 12-hex-character prefix; the operator key only needs the middle segment
to be valid hex. Registration is idempotent: the row is keyed by the token's own
prefix, so a restart neither disables the key nor issues a second one. The boot
log says it happened:

```text
level=INFO msg="registered the operator API key" tenant=operator
```

Three behaviours to know before you rely on it:

- **Operator routes need a server that asks for a sign-in.** The gate is the
  handler's, not the middleware's: without one there is no principal at all, and
  every operator route answers `403 this endpoint is reserved for the
  operator` to everyone. An operator key set on such a server registers fine and
  opens nothing.
- **Only the key, never a session.** Even a signed-in account whose tenant is
  the operator tenant is refused; provisioning is a machine action and the
  credential for it is a credential you can put in a pipeline.
- **Rotation is restart + revoke.** A changed environment variable takes
  effect on the next boot; until then the old key keeps working, and a
  restarted server with a new key leaves the old row valid until you revoke
  it with `DELETE /api/v1/api-keys/{id}`. Emptying the variable does not
  unregister a key that is already stored.

The variable's own name is configurable (`auth.operator_key_env`, default
`KILASFLOW_AUTH_OPERATOR_KEY`): see the [configuration
reference](/operate/configuration-reference/).

## Provisioning: tenant, user, key

The operator's operations are under `/api/v1/tenants`, and all require the
operator credential ([the generated reference](/reference/api/tenants/) has
every field). The provisioning sequence a host runs per customer is three
calls, and each one was verified against a live server for this page:

```sh
BASE=http://127.0.0.1:8080
OP="Authorization: Bearer $KILASFLOW_AUTH_OPERATOR_KEY"

# 1. The tenant. The ID is stable — it appears in URLs and on every row
#    scoped to this tenant — and must match ^[a-z0-9][a-z0-9_-]*$.
#    A taken ID answers 409, so a mistyped create is never mistaken
#    for a successful one.
curl -X POST "$BASE/api/v1/tenants" -H "$OP" -H 'content-type: application/json' \
  -d '{"id":"acme","name":"Acme"}'
# → 201 {"id":"acme","name":"Acme","createdAt":"…","userCount":0}

# 2. The tenant's first user: a dashboard account. The email is unique
#    across the deployment, because login presents an address and nothing
#    else; the password is hashed with PBKDF2 before it reaches the store.
curl -X POST "$BASE/api/v1/tenants/acme/users" -H "$OP" -H 'content-type: application/json' \
  -d '{"email":"dev@acme.example","name":"Dev","password":"…"}'
# → 201 {"id":"usr_…","tenantId":"acme","email":"…","createdAt":"…"}

# 3. The tenant's first API key — the credential your backend holds.
curl -X POST "$BASE/api/v1/tenants/acme/api-keys" -H "$OP" -H 'content-type: application/json' \
  -d '{"label":"acme backend"}'
# → 201 {"id":"…","prefix":"…","label":"acme backend","token":"kfa1_…","createdAt":"…"}
```

The token in step 3 is shown exactly once. This is the one surface with no
read-back path for another tenant's keys, because the key listing is scoped to
the caller's own tenant. Store it then. With the SDK the same three calls are:

```ts
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
// Every method here requires the operator credential.
const tenant = await client.createTenant({ id: "acme", name: "Acme" });
const user = await client.createTenantUser(tenant.id, {
  email: "dev@acme.example",
  name: "Dev",
  password
});
const key = await client.createTenantApiKey(tenant.id, { label: "acme backend" });
// key.token — shown exactly once
```

The rest of the surface: `GET /tenants` and `GET /tenants/{id}` read back
(`userCount`, `settings` and `settingsVersion` included), `PATCH /tenants/{id}`
changes the tenant's [settings](#tenant-settings), `disable`/`enable` on a user stop and resume the
account signing in (a disabled account's sessions are cut too), a password
set replaces the old one immediately, and `DELETE /tenants/{id}` purges the
tenant. [Tenant deletion](/operate/tenant-deletion/) says what that purge
removes, and how it behaves when repeated.

## What a tenant used

`GET /tenants/{id}/usage` answers what a tenant used over a range of UTC days:
runs by trigger and outcome, node runs, run time, and model calls and tokens by
model. Bill from it, or check a plan against it. `granularity` is `day` (the
default), `month` or `total`.

```sh
curl "$BASE/api/v1/tenants/acme/usage?from=2026-11-01&to=2026-11-30&granularity=month" -H "$OP"
```

In the SDK it is `client.getTenantUsage("acme", { granularity: "month" })`, and
in the CLI `kilasflow tenant usage acme --granularity month`. The tenant reads
the same figures with its own key at `GET /api/v1/usage`. Deleting runs or
workflows, or letting `execution.retention` delete them, does not change the
figures. Deleting the tenant does, so read them first.

## Tenant settings

A tenant carries a settings document the operator changes live, without a
restart. `GET /tenants/{id}` returns it as `settings` (an object, `{}` when the
tenant has none) with `settingsVersion`, which counts the writes that changed
it.

```bash
curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
  -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"settings":{"rateLimit":{"runPerMinute":30}}}'
```

```ts
await client.updateTenant("acme", { settings: { rateLimit: { runPerMinute: 30 } } });
```

The body is a merge patch, section by section: an object is merged field by
field into what is stored, and `null` removes a field, or a whole section, so
the tenant falls back to the deployment configuration for it. Sections are
flat: each field holds one value and is replaced whole, never merged into. Resending a patch
that changes nothing leaves `settingsVersion` where it was.

The `rateLimit` section replaces the deployment's `ratelimit.*` defaults for
this tenant:

| Field | Replaces | Bounds |
| --- | --- | --- |
| `runPerMinute` | `ratelimit.run_per_minute` | 1 to 1,000,000 |
| `webhookPerMinute` | `ratelimit.webhook_per_minute` | 1 to 1,000,000 |
| `eventsPerMinute` | `ratelimit.events_per_minute` | 1 to 1,000,000 |

The `nodes` section holds the tenant's own lists of built-in node types, which
are **added to** the deployment's `nodes.allow`, `nodes.deny` and `nodes.grant`
rather than replacing them:

| Field | Adds to | Value |
| --- | --- | --- |
| `allow` | `nodes.allow` | built-in node types; when the combined list is not empty, only these built-ins (and the engine-required triggers) are visible to the tenant |
| `deny` | `nodes.deny` | built-in node types hidden from the tenant; deny wins over allow, and the engine-required triggers cannot be named |
| `grant` | `nodes.grant` | built-in node types kept to the server's own workspace that this tenant gets too: `kilasflow.executeCommand`, which [runs programs on the server](/guides/execute-command/#give-it-to-a-customers-workspace) |

A type that is not a registered built-in, or an engine-required type on `deny`,
is refused with `tenant_settings_invalid` at `body.settings.nodes.deny[N]`. A
hidden type is absent from the node catalogue and refused as `node.not_available`
when a workflow is activated, run or claimed. The semantics are in
[Tenant-scoped nodes](/guides/tenant-scoped-nodes/#allowing-or-denying-built-in-nodes).

The `notifications` section names the one endpoint the tenant's signed
notifications go to (`url`) and which events it hears (`events`, by default
`execution.failed` only). The events, the signature and the delivery log are in
[Notifications](/operate/notifications/).

The `limits` section holds the tenant's plan quotas. The deployment has no
workflow or execution quota of its own, so for those two an absent field, or
`0`, is no limit. Data tables and agent memory always have a deployment bound
(`datastore.max_datastores_per_tenant`, `datastore.max_rows_per_datastore` and
`ai.max_memory_messages_per_tenant`), so for those three an absent field, or
`0`, keeps the deployment's bound, and a positive value replaces it for this
tenant, higher or lower:

| Field | Bounds | What it limits |
| --- | --- | --- |
| `maxActiveWorkflows` | 0 to 100,000 | How many of the tenant's workflows may be active at once |
| `maxConcurrentExecutions` | 0 to 10,000 | How many of the tenant's executions the workers run at once, across every worker process |
| `maxDatastores` | 0 to 100,000 | How many data tables the tenant may own |
| `maxRowsPerDatastore` | 0 to 1,000,000,000 | How many rows each of the tenant's data tables may hold |
| `maxChatMemoryMessages` | 0 to 100,000,000 | How many messages the tenant's Simple Memory conversations may hold in the server's database, across all its workflows and sessions |

```bash
curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
  -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"settings":{"limits":{"maxActiveWorkflows":25,"maxConcurrentExecutions":4}}}'
```

An activation, or a publish of a named revision, that would take the tenant
past `maxActiveWorkflows` is refused with `409` and the problem code
`active_workflow_limit_reached`, its `value` carrying `limit` and `active`.
Only the tenant's workflows that are active now count; republishing an active
workflow and deactivating one are never refused. Lowering the limit below the
current count deactivates nothing: it refuses the next activation until enough
workflows have been deactivated.

`maxConcurrentExecutions` refuses nothing. A run past it is accepted, stays
`queued` (never failed), and is claimed as soon as one of the tenant's running
executions finishes; meanwhile the workers take other tenants' runs, even
newer ones, so one tenant at its quota cannot occupy the shared worker pool. A
sub-workflow that runs inline in its parent shares its parent's slot. Raising
or removing the limit lets the queued runs through at the next claim.

It also changes how the tenant's [API
endpoints](/concepts/api-endpoints/#durable-or-fast) run. With a limit set, one
left on *Automatic* goes through the queue, which is slower per request. A *Fast*
one never queues: each process counts the tenant's fast runs on their own and
holds them to the same number.

`maxDatastores` refuses the creation of a data table past it, and
`maxRowsPerDatastore` refuses an insert (or an upsert of a new row) past it,
with the same messages as the deployment's bounds, naming the limit. Lowering
either deletes nothing: the tables and rows already held keep serving and stay
writable, and only new ones are refused.

`maxChatMemoryMessages` refuses nothing, because the session ids that open
conversations come from the tenant's end users: a refusal would let any of them
fill the quota and then fail every agent turn the tenant runs. A write that
takes the tenant past it instead evicts the tenant's least recently written
conversations, each one whole, until the tenant holds a hundredth less than the
quota (exactly the quota when it is under 100). The conversation being written
is never evicted to make room for itself; if it alone holds more than the
quota, its oldest messages go, so the quota is also the widest window the
tenant's agents get. Another tenant's conversations are never counted, read or
evicted. Lowering the quota evicts nothing by itself: the tenant's next write
does. The bound applies to `ai.memory_store: database` (the default); Postgres
Chat Memory and Redis Chat Memory keep conversations in the tenant's own
server, which it bounds itself.

Every limit is read from the stored section inside the transaction that
enforces it, so a change applies on every process as soon as the `PATCH` answers.
The one exception is the count of *Fast* endpoint runs, which follows within 5
seconds. The section is the operator's:
the only way to write it is `PATCH /tenants/{id}` with the operator credential,
so a tenant's own key, a signed-in account or an embed session cannot raise
its own quota.

The `endpoints` section has one switch, `publicDocs`. When it is `true`, the
tenant's API reference is published for anyone with its address: the OpenAPI
document at `/endpoints/<handle>/openapi.json` and a reference page at
`/endpoints/<handle>/docs`. Unset or `false`, both answer the same `404` as any
path no endpoint serves. The tenant's own key always reads the document at
`GET /api/v1/endpoints/openapi.json`. See
[API endpoints](/concepts/api-endpoints/#openapi-and-docs).

```bash
curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
  -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"settings":{"endpoints":{"publicDocs":true}}}'
```

A patch with any problem writes nothing. The answer is a problem document with
one entry in `errors[]` per problem, its `location` naming the key
(`body.settings.rateLimit.runPerMinute`) and its `value.code` one of:

| Code | Status | Meaning |
| --- | --- | --- |
| `tenant_settings_unknown_key` | 422 | A section or field this server does not accept |
| `tenant_settings_invalid` | 422 | A value its section refused: not an object, the wrong type, or out of bounds |
| `tenant_settings_conflict` | 409 | The settings kept changing under the update; read them again and retry |

A change applies at once on the process that served it and within 5 seconds on
every other process. The difference from deployment configuration, and which
one wins, is in
[Tenancy and embedding](/concepts/tenancy-and-embedding/#tenant-settings-versus-deployment-configuration).

## Isolation: what a tenant's key can reach

Every row the server stores carries a tenant identifier, and every repository
call takes a tenant scope resolved from the caller's credential. The
consequence has a precise wording worth internalizing: **a row belonging to
another tenant does not fail a permission check. It does not exist.** The `acme`
key above lists one workflow after `birch` is created, because it was never
shown anything else. Verified live:

```sh
$ curl "$BASE/api/v1/workflows" -H "Authorization: Bearer $ACME_KEY"
# → only acme's workflows, always
$ curl "$BASE/api/v1/tenants" -H "Authorization: Bearer $ACME_KEY"
# → 403 this endpoint is reserved for the operator
```

Tenants share one database and one process; the boundary is the storage
scope, not a sandbox. Two deliberate exceptions live outside it: the
pre-authentication lookups login needs (finding an account by email,
authenticating a key by prefix), and the operator surface itself.

## Scoped API keys

A tenant-wide key, which is what step 3 above mints, can do everything its
tenant can. For a backend that only needs some of it, `POST /api/v1/api-keys`
mints a **scoped key**: a list of scopes, optionally bound to one workflow, with
optional expiry:

```sh
curl -X POST "$BASE/api/v1/api-keys" -H "Authorization: Bearer $ACME_KEY" \
  -H 'content-type: application/json' \
  -d '{"label":"etl runner","scopes":["workflow:run"],"workflowId":"wf_…"}'
```

A scoped API key may hold five scopes. Two more exist but are for embed sessions
only: a scoped key cannot publish a revision or change activation, which stay
with the tenant-wide key:

| Scope | Allows |
| --- | --- |
| `workflow:read` | Read the tenant's workflows (or the bound one): document, versions, diagnostics, webhooks, contract, export; validate and convert documents; read executions and their files; read the node catalogue, credential types and credential names. A key without a `workflowId` also reads schedules, variables, published endpoints with their requests and statistics, published tools, usage, the overview and the notification log. |
| `workflow:write` | Create, save, duplicate and restore workflows; write schedules and variables; implies `workflow:read`. |
| `workflow:run` | Run the tenant's workflows (or the bound one), retry and cancel their executions, and call published tools; implies `workflow:read`. Running an unsaved draft needs `workflow:write` as well. |
| `datastore:read` | List data tables and read their definition, rows and files, and export them. |
| `datastore:write` | Insert, update, upsert and delete rows, import CSV, and upload or clear files; implies `datastore:read`. |

Two implications are built in (`workflow:write` and `workflow:run` each imply
`workflow:read`; `datastore:write` implies `datastore:read`) and nothing crosses
families: a datastore-only key cannot so much as list workflows. What no scope
covers needs the tenant-wide key: activating and publishing, importing and
deleting workflows, deleting runs, host metadata, saving and testing credentials,
publishing events, changing a data table's columns, minting keys and embed
sessions, and the live event feeds. With a
`workflowId`, the binding is absolute: other workflows answer `404`
`Workflow not found.`, not `403`, because a token confined to one workflow must
not be able to probe which sibling ids are real. Lists that span the workspace,
the workflow list included, answer it `403`. The node pickers hold to the
same binding: a bound key's load-options lists only its own workflow and no data
tables, and a request naming another workflow is refused. Refused operations
carry `403` with a sentence naming what the key cannot do.

No scope answers an approval, a form or a webhook wait, so a scoped key reads a
waiting execution without its `resumeUrl` and `approvalUrl`; `resumeAt` and
`waitingChatMessage` stay.

`expiresAt` (RFC 3339) stops the key working from that moment. There is no cron:
the check is per request. A past value is refused at mint
(`the key would never work`). Rotation is the same everywhere: mint the
successor, move new work to it, revoke the old (`DELETE /api/v1/api-keys/{id}`,
which is immediate and permanent, with the row kept so an audit has something to
name). A scoped key cannot mint another key; that is a tenant-wide action by
design.

## 401 and 403

The two statuses mean different things and every client should branch on
them:

- **401** is *who are you*: no credential, an unknown, revoked or expired
  key, an invalid session. The answer is identical for all of them on purpose:
  an unknown key and a wrong secret are indistinguishable, and both mean "get a
  new credential". Retrying with the same credential will not help; rotating
  will.
- **403** is *not you*: authenticated, and either not the operator, or a
  scope the credential does not hold. Retrying will never help; minting a
  differently-scoped credential might.

## Authentication for humans: sessions, and no SSO

Dashboard login is an email and a password: `POST /api/v1/auth/login` sets an
`HttpOnly`, `SameSite=Lax` session cookie (12 hours by default,
`auth.session_ttl`), stateless and signed with the auth signing key. There is
**no SSO today**: no OIDC, SAML or LDAP connector exists in the server, and an
integrator evaluating "auth/SSO" should read that as a hard no for this release.
The recommended pattern for a host product is the one the embed model already
implies: **your product authenticates its users however it authenticates them,
and it mints KilasFlow credentials (tenant keys, scoped keys, embed sessions) on
their behalf.** KilasFlow never sees your users; it sees your backend's
credentials. See [Embedding and multi-tenancy](/concepts/tenancy-and-embedding/)
and [Security posture](/operate/security/).

## A note on the first boot

The operator key works from the first start, before the server has an owner: it is
a credential of its own. To provision a server no person opens, set
`KILASFLOW_AUTH_ENABLED=true` with it. That also closes the page that creates the
owner, so nobody else can become one. To have a dashboard account as well, set
`auth.bootstrap_email` and `KILASFLOW_BOOTSTRAP_PASSWORD`; the account is created
once, on an installation that has no users.
[Security](/operate/security/#who-can-use-the-server) and
[Configuration](/operate/configuration/) cover the rest of the boot.
