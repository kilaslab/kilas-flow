---
title: What separates tenants
description: How KilasFlow decides which customer a request belongs to, and what an embedded editor is allowed to touch.
sidebar:
  order: 7
---

A **tenant** is one customer inside your KilasFlow install. Every stored row
belongs to one tenant, and a request finds only its own tenant's rows: anything
else answers as if it did not exist. All tenants share the same tables in the
same database.

If you embed the editor, your backend also creates an **embed token** for each
session. The token *narrows* what a request may do, to one workflow for example.
It never adds a right.

None of this protects a server that asks nobody to sign in: every caller is then an
administrator, and every request belongs to the tenant `default`. A new server
asks. One that ran without a sign-in before 0.2.0 does not until it has an owner.

## Tenant scope

Every tenant-facing repository operation takes a `TenantScope` as its first
argument. That is the signature rather than a convention, so a caller cannot
forget the tenant by accident.

```go
type TenantScope struct {
	ID string
}
```

It is not a universal property of the repository layer, and it would be
misleading to say so. Operations that are not acting *for* a tenant do not take
one: `ClaimNext` takes a worker ID because it claims whatever execution is next
regardless of who owns it, and then carries that row's tenant forward;
`ClaimDue` does the same for schedules; webhook routing resolves a binding from
the opaque route and *derives* the tenant from it; logging in and authenticating
an API key cannot be scoped because they are what decide the tenant. Each of
those is a deliberate entry point. Still, "unscoped repository call" is a real
category, so review one carefully rather than trusting the signature to have
caught it.

For everything a request can reach, scoping is enforced by a `WHERE` clause
rather than by a check in a handler.
The consequence you will see repeated through the code is that a resource
belonging to another tenant does not *fail a permission check*, it **does not
exist**: a sub-workflow call naming a workflow ID from another tenant is refused
as "not found", not as "forbidden". The executor never reaches into storage
itself: credentials, binaries and sub-workflow calls all go through interfaces
the runtime scopes first. That keeps tenant enforcement in one place instead of
in every node.

The one documented exception is that logging in and authenticating an API key
cannot be tenant-scoped, because those are the operations that *decide* the
tenant.

### Where the tenant comes from

A resolver runs on every request, with this precedence:

1. an **embed session**, if one is on the request;
2. the authenticated **principal**, if authentication is on and succeeded;
3. a **fallback**.

An embed session wins over an API key because it is the narrower authority of
the two.

The fallback is where a deployment's posture shows. On a server that asks nobody to
sign in, the fallback is the tenant literally named `default`, so a request without
a credential gets it. On any other the fallback is the empty string, which is a tenant that owns nothing, so an unauthenticated request that
somehow reached a handler finds an empty world rather than the shared one.

## Authentication

Whether a server asks for a credential is a state it keeps in its database, one of
three:

- **New.** It has no owner and answers nobody until the first visit [creates
  one](/operate/security/#who-can-use-the-server).
- **Required.** It has an owner, and nothing under `/api/v1` works without a
  credential. Nothing leads back from here but the setting below.
- **Open.** It was in use without accounts before this state existed. Reaching the
  port is equivalent to being an administrator, the log says so at every start, and
  creating the owner closes it.

A request reads the state, so one process that creates the owner closes every
replica within a second. `auth.enabled` set to `true` or `false` decides instead of
the state; `auto`, the default, leaves it to the state. A database that cannot be
read counts as required.

Three credential forms are accepted, tried in this order:

| Form | Shape | Used by |
| --- | --- | --- |
| Stream ticket | `kft1` prefix, single-use, 30-second ceiling | `GET /executions/{id}/events`, where a browser cannot set a header |
| API key | `kfa1_<prefix>_<secret>`, presented as a bearer token | machine callers, host backends |
| Session cookie | `kfs1` prefix, `__Host-` cookie, 12-hour default | the dashboard |

Six operations stay open because they must: `/health`, `/ready`, `/auth/login`,
`/auth/logout`, and the two that give a server its owner, `GET /setup` and
`POST /setup/owner`. API key secrets are stored as SHA-256 hashes
and compared in constant time; passwords use PBKDF2-SHA256 at 600,000 iterations
against a decoy hash, so a login for a user that does not exist costs the same as
one that does.

The authentication middleware is scoped to the `/api/v1` prefix, because the same
mux also carries the public [webhook surface](/concepts/webhooks/) and the SPA's
static assets, and neither can present a credential.

A request carrying an embed token bypasses the API-key requirement by design:
the token is itself the credential, and it grants strictly less.

## The embed boundary

The host's backend mints a session, hands the token to its own frontend, and the
frontend passes it to the editor in an iframe. The token is the only thing that
crosses, and it is minted server-side so the host's authorization decision (*may
this user edit this workflow?*) is made where the host's data lives. KilasFlow
cannot make that decision for the host and does not try to.

### The token

```
kfe1.<base64url(payload)>.<base64url(hmac-sha256)>
```

Three parts, always. The prefix exists so the format can change without an older
token being reinterpreted under new rules. The signing key comes from the
environment variable named by `embed.signing_key_env`, defaulting to
`KILASFLOW_EMBED_SIGNING_KEY`, and must be **exactly 32 bytes**. It is accepted
as base64, hex or raw, and rejected at boot at any other length. The embed
package shares no key with the authentication package; a key that signed both
would let a forged value of one kind be presented as the other.

Verification order is load-bearing and stated as such in the code: **the
signature is checked before the payload is parsed**, so a forged token is
rejected without its contents ever being interpreted. Only after a constant-time
signature comparison passes does the payload get base64-decoded and unmarshalled,
and only then is expiry checked.

The payload names one tenant, exactly one subject (one workflow, one datastore
or one [host metadata folder](/guides/embed-sessions/#workspace-sessions), never
two), a set of scopes, one exact origin, the confinement of a workflow or
workspace session, and its issue and expiry times. A workspace session is
checked against its own short list of operations before the table every other
session shares, because "no single workflow" must not read as "any workflow".

### Scopes and the implication rule

Five workflow scopes exist: `workflow:read`, `workflow:write`, `workflow:run`,
`workflow:publish` and `workflow:activate` (a datastore session has its own
two, `datastore:read` and `datastore:write`). A session must carry at least one:
a session with none could do nothing, so an empty request is a mistake rather
than a read-only default. An unrecognised scope is refused at mint time rather
than ignored.

The only implication runs downward toward read: **`workflow:write`,
`workflow:run`, `workflow:publish` and `workflow:activate` each imply
`workflow:read`.** A session that can save must be able to load, one that can
run must be able to see what it ran, and one that can make a revision live must
be able to see what it is making live. Nothing implies write, run, publish or
activate.

Publishing and activation are the three-level part of the vocabulary: write
saves drafts, `workflow:publish` pins a named revision as the version
production traffic runs, and `workflow:activate` turns the workflow on and off.
A host grants each on purpose; see
[publish and activate authority](/guides/embedding/#publish-and-activate-authority).
Both are embed-session scopes only: a scoped API key cannot be minted with them.

### Lifetime

Fifteen minutes by default, thirty minutes maximum. A request for longer is
clamped rather than refused.

An embed token travels through a host page and sits in a browser, so it is
deliberately short: a leaked one is only useful for minutes. A session is never
extended and there is no refresh endpoint. A host that needs a longer editing
session mints another token, which is cheap and is also the point at which the
host re-checks that the user is still allowed. The SDK's `setSession` hands the
new token to a mounted editor without a reload; see [lifetime and
refresh](/guides/embed-sessions/#lifetime-and-refresh).

### Origin matching is exact

The comparison is a string equality of normalized origins: scheme plus
lowercased host and port. There is no wildcard and no suffix match, and the
reason is written into the code: an embed token is minted for one host page, and
"trust anything under this domain" is precisely the loophole a subdomain
takeover walks through.

Two separate checks use it. At mint time the requested origin must appear in the
deployment's `embed.allowed_origins` list, and an **empty allowlist means
nothing is allowed**. Defaulting to "everything" would silently publish the
editor to any site that framed it. Then on every subsequent request the
request's `Origin` header is re-checked against the session's own origin, so a
token copied into another page stops working there.

The editor iframe is the one caller that check has to make room for. KilasFlow
serves it, so its saves and runs carry KilasFlow's own origin and not the host's:
`server.public_url` when that is set, otherwise the request's scheme and `Host`.
That origin passes only when the frame's `X-KilasFlow-Embed-Parent` header names
the session's origin. The frame sets the header from the `event.origin` of the
session message it accepted, which the browser vouches for, and sends it on every
request, its reads included. A request whose header names any origin but the
session's is refused before its `Origin` is looked at. So a different page that
frames the editor and hands it a token minted for another host is refused on
every request the frame makes, reads as well as saves and runs, the same as any
foreign page. When the browser sends `Sec-Fetch-Site`, it must say `same-origin`.
Browsers send that header only to secure origins, so it is never required.

One caveat worth knowing: a request that sends **neither** an `Origin` nor an
`X-KilasFlow-Embed-Parent` header skips the per-request check. A browser leaves
`Origin` off a same-origin read, which is how the editor loads its workflow, and
the editor's reads pass on the parent they name. A browser does not leave
`Origin` off a cross-origin request, but a non-browser client can leave off
both.

### The handshake

```
  host backend                   host page                     editor iframe
  ────────────                   ─────────                     ─────────────
  POST /api/v1/embed-sessions
    { workflowId, scopes,
      origin, ttlSeconds? }
    (tenant comes from the
     caller, not the body)
        │
        └──▶ kfe1.… token ──▶ mountWorkflowEditor()
                                  │  iframe at <origin of
                                  │  baseUrl>/embed/<workflowId>
                                  │                          ┌──────────────┐
                                  │◀── postMessage           │  loads,      │
                                  │    'kilasflow:embed-ready'│  announces  │
                                  │     (protocol: 2)        └──────────────┘
                                  │
                                  ├── postMessage
                                  │   { type: 'kilasflow:embed-session',
                                  │     token, expiresAt }
                                  │   targetOrigin = editor's exact origin
                                  │
                                  │◀── 'ready' | 'workflow-saved'
                                  │    'workflow-published'
                                  │    'execution-started' | 'execution-finished'
                                  │    'dirty-changed'
                                  │    'session-expiring' (60s before expiry)
                                  │    'unauthorized' | 'error'
                                  │
                                  ├── a second 'kilasflow:embed-session'
                                  │   refreshes the token without a reload
```

Every message is posted to an explicit target origin, never `'*'`, which would
hand the token to whatever happens to be in the frame. Every message received is
checked against `event.origin` before it is read. A handshake that does not
complete within fifteen seconds calls the caller's `onError`; the iframe is left
in place, and tearing it down is the host's decision.

### What a session may actually do

The middleware answers one question: *is this request inside this session's
authority?* It asks it about **what the request targets**, not about which
handler will run.

The answer for every operation, per scope, is the generated
[embed permit table](/reference/api/embed-permits/). It is not written by hand:
the code that enforces the rules is asked about each operation in the API
document, and CI fails when the table and the code disagree. In outline:

- **A workflow session** may read the node and credential-type catalogues, list
  the credentials its confinement grants (names only, paged over those alone, so
  no cursor names another), and work on its own workflow under the scopes it
  holds: read, save with `workflow:write`, run with `workflow:run`, publish a
  revision with `workflow:publish`, activate with `workflow:activate`. With
  `workflow:run` it also answers a question a
  [Respond to Chat](/concepts/chat-trigger/#in-the-embedded-editor) node asked
  its own user (see [Answering a chat](#answering-a-chat)). It may list
  executions only with its own `workflowId`. A path naming a different workflow is
  refused as scoped to a different workflow.
- **A datastore session** may read and write the rows of its own datastore under
  `datastore:read` and `datastore:write`, and nothing else. See
  [Datastore sessions](/guides/embed-sessions/#datastore-sessions).
- **A workspace session** may list, read, create and duplicate the workflows of one
  folder, and nothing else. See [Workspace
  sessions](/guides/embed-sessions/#workspace-sessions).
- **No session** may import or delete a workflow, manage credentials, schedules or
  variables, call the workspace's tools, mint a session or a key, call the operator
  surface, or answer an approval.
- **Anything else** is refused.

Executions, and datastores by id, are the places the middleware does not settle
the question. It cannot: whether an execution belongs to the session's workflow
is a fact in the database, not in the URL, and a datastore session must read
another datastore's id as unknown rather than as forbidden. So the middleware
checks the scope and the handler checks ownership, with `ownsExecution`, an
inline equivalent in the event stream, and `ownsDatastore`. Each answers `404`
for what is not the session's, so a session learns nothing about resources it
does not own.

### Answering a chat

Resuming a waiting run is refused to an embed session: a page that could name
any wait could have its user approve what somebody else was asked. One wait is
excepted, the question a Respond to Chat node asked in the embedded editor's own
chat, because there the person asked and the person answering are the same.

What proves that is the run's record. It keeps the `actor.id` the host signed
into the token that started it, and `POST /executions/{id}/chat-reply` takes a
reply only from a session with that same actor, on the run's own workflow, with
`workflow:run`. The run must be a manual one that a chat message started, not a
retry, and must be waiting on the chat in the session the reply names. An
approval, a form and a webhook wait never qualify, and no resume token is
involved. The actor and not the token's own id decides, so the conversation
survives the tokens a host mints one after another; the chat's `sessionId`
decides nothing alone, since every user of the workflow can read it on the run.
A session with no actor cannot be told from another, so it answers none.

This is the one place where the actor permits something as well as naming who
acted: two users minted with the same `actor.id` are one user here.

### Anything else

The last arm is the important one, and it is a genuine default arm rather than a
list of exclusions:

```go
default:
	// Listing every workflow, minting another session or another key,
	// managing tenants, installing a pack: none of that belongs to a
	// confined credential, and a route added later lands here rather than
	// in an allow list somebody has to remember to update.
	return http.StatusForbidden, subject.Denial("cannot use this endpoint")
```

A route added tomorrow is denied to embed sessions until somebody deliberately
permits it. That is the correct direction for a security boundary, and it is the
opposite of what an enumerate-the-forbidden approach would give.

### Credentials in a confined caller's document

The table bounds what a session may *call*. The document it saves is checked
too, at every point where it hands one to the server or makes one live: a save,
a publish, an activation, a restore, a run and a retry. It is checked against a
confinement minted into the token from the revision the workflow's owner
published. That holds the credentials, data tables and sub-workflows that
revision uses, plus whatever the host declared in the mint body's `allow` set,
and nothing else. The host's ids are checked against its tenant at mint, and
`"tenant"` opens a whole kind only for a tenant-wide key; see [the embedding
guide](/guides/embedding/#what-the-editor-may-reference-confinement-and-allow).
The error workflow a document names is held to the same confinement. Two nodes are
refused whatever the grant: the KilasFlow node, which reaches every workflow of the
workspace, and the Coding Agent. [Event streams](/guides/live-updates/), Send Event
and a Respond to Webhook node that opens one, need `"tenant"` for workflows, because
their channels belong to the whole workspace.

That check on credential **ids** is not enough on its own. A guest holding
`workflow:write` may edit where a request goes (an HTTP node's URL, a chat model
node's base URL), so a credential it was granted, attached to a node it wrote,
could be sent to a host it runs. Two rules close that:

- **A session may not save or run a document that attaches an unscoped
  credential**, one that is sent over HTTP and has no allowed domains of its own
  or from its type. A scoped credential is refused at every host outside its
  scope, whatever URL the guest types, so this is the whole rule: it does not
  try to predict which host a node will reach, which an expression decides only
  at run time. OpenAI, OpenRouter, Google, Telegram and WAHA credentials have a
  default scope and pass; database, SQLite and JWT credentials are never sent on
  a request whose URL a node chooses and pass too, and so does a credential a
  Webhook or Form trigger uses only to verify the requests arriving at it, so
  the [embedding guide](/guides/embedding/)'s header-protected trigger keeps
  working. A generic HTTP credential the owner never scoped, on a node that
  calls out, is refused, and the refusal says so. Scoping it is the fix. A
  disabled node is skipped, since it never runs; switching it back on is a save,
  and is checked. The grant check above is not relaxed for a disabled node: what
  a session may reference does not depend on whether the node is switched on.
- **A node may carry only the credential types it declares.** The compiler
  refuses anything else, so a granted OpenAI key cannot be moved onto an HTTP
  Request node.

The refusal names the node and the credential id, never the credential's name.
A credential outside the session's grant is refused as ungranted without the
session learning whether it is scoped.

A **scoped API key** (an agent token) is held to the unscoped-credential rule as
well, on create, save, restore, run and retry. It is not held to the minted
grant: a key has no minted confinement, and choosing which of the tenant's
credentials a workflow uses is inside the authority the tenant gave its own
automation. Reading a secret is not, which is what the rule stops. A tenant-wide
key and the dashboard are unaffected.

The token is read from an `X-KilasFlow-Embed` header, or from an
`Authorization: Bearer` value **only if** it starts with `kfe1.`, so an API key
in that header is never mistaken for an embed token.

When no token is present the middleware is inert. When a token is present on an
instance with no embed signing key configured, the answer is `503` saying
embedding is not configured, rather than a silent pass. Embedding is opt-in:
with no key the endpoints say so clearly and the middleware refuses every token,
rather than the editor silently being frameable.

## Multi-tenancy today: what is and is not true

**The plumbing is complete.** Every row carries a tenant, every repository call
takes a scope, the resolver has a real precedence order, and both authentication
and embed sessions supply real tenant identifiers.

**A tenant is a row with a settings document.** The `tenants` table holds an
id, a name, timestamps and the tenant's settings, and `users` and `api_keys`
reference it with an `ON DELETE RESTRICT` foreign key so an identity cannot
outlive its tenant. The settings are changed live by the operator with
`PATCH /api/v1/tenants/{id}`. They hold five sections: `rateLimit`, a
tenant's own per-minute allowances; `nodes`, the built-in node types the
tenant may or may not use; `notifications`, where its signed events go;
`limits`, its plan quotas; and `endpoints`, whether it publishes its API
reference. See
[Tenant settings](/operate/tenants/#tenant-settings).

**Quotas cover workflows, runs, data tables and agent memory.**
`limits.maxActiveWorkflows` refuses an activation past it with
`active_workflow_limit_reached`, and `limits.maxConcurrentExecutions` keeps a
tenant's runs past it queued, so one tenant at its quota cannot occupy the
shared worker pool (`execution.max_concurrent` per process) and starve the
rest. Both are enforced in the database transaction that would exceed them, so
they hold across every worker process. `limits.maxDatastores` and
`limits.maxRowsPerDatastore` replace the deployment's `datastore.*` bounds for one
tenant. Webhook, run and event throughput is the separate `rateLimit` section.

**Workers are shared out by tenant.** A free worker takes the oldest queued run of
the tenant with the fewest runs in progress, so one tenant's burst does not hold
every worker while others wait. A quota still helps when a few long runs would fill
the pool. [Metrics](/operate/metrics/#the-tenant-label) can show each tenant's queue
and its runs in progress, and each finished run is
[metered](/reference/api/usage/) for its tenant.

**A tenant's stored agent conversations are bounded.** Simple Memory keeps
conversations in the shared database, keyed by session ids that arrive from
end users' chat clients, so each tenant may hold at most
`ai.max_memory_messages_per_tenant` messages (100,000 by default, or its own
`limits.maxChatMemoryMessages`); past it the tenant's least recently written
conversations are evicted, never another tenant's. Postgres Chat Memory and
Redis Chat Memory are not bounded by KilasFlow: they write to the server the
tenant's own credential names, and Redis Chat Memory writes the session key as
the Redis key itself, unprefixed, as n8n does. Tenants must therefore never
share one Redis database through these nodes: give each its own credential
with its own database (or its own server, or a Redis ACL user limited to its
own key pattern), and prefix the Session Key expression
(`acme:chat:{{ $json.sessionId }}`). An end user who picks the session id
otherwise reads, appends to or, through the Chat Memory Manager, deletes any
key of that database. See
[Safety boundaries](/concepts/safety-boundaries/#what-is-not-defended).

### Tenant settings versus deployment configuration

Two things shape how a tenant is served, and they answer different questions.

- **Deployment configuration** is the baseline every tenant shares. It is the
  config file and environment the process reads once at boot, and changing it
  means a restart.
- **Tenant settings** are per-tenant rows, changed live through the operator
  API. A change applies at once on the process that served the update and
  within 5 seconds on every other process (each caches a tenant's settings for
  at most that long and re-checks the stored version).

Where both speak to the same thing, the tenant's setting wins over the
deployment default for that tenant, and setting it to `null` falls back to the
default again. The deployment's bounds and prohibitions always win: a tenant
setting is validated against the same limits the configuration enforces (a
`rateLimit` allowance is 1 to 1,000,000 per minute, as `ratelimit.*` is), and
it can only adjust what the deployment allows, never switch off what the
deployment forbids. Node-pack visibility (`packs.visible_to`) stays deployment
configuration. The `nodes` section is the one that adds rather than replaces: a
tenant's allow and deny lists are united with the deployment's `nodes.allow` and
`nodes.deny`, and deny wins, so a tenant setting can hide more built-ins from
that tenant but can never lift a deployment deny. Its `grant` list is how the
operator gives one tenant [Execute Command](/guides/execute-command/), which is
otherwise in the server's own workspace alone.

Each section is registered by the code that reads it and validated by that
code, so a key no consumer registered is refused with
`tenant_settings_unknown_key` rather than stored as a setting that applies to
nothing.

**A tenant is created through the operator API.** `POST /api/v1/tenants` adds one, answers
`201` with a `Location` header, and answers `409` if the ID is already taken, so a mistyped
create is never mistaken for a successful one. `POST /api/v1/tenants/{id}/users` creates the
tenant's first account and `POST /api/v1/tenants/{id}/api-keys` mints a key on its behalf, which
is what makes a new tenant usable without a raw insert. Every one of those
operations requires the operator credential, an API key scoped to the operator
tenant. A customer's key and any session are refused. Three older paths still
exist: the identity migration seeded `default` plus every distinct tenant
already present in `workflows` and `credentials`; `auth.bootstrap_tenant` is
ensured on every boot; or an operator inserts a row directly. Workflow and
credential rows, by contrast, will happily carry any tenant string, because
those tables predate the `tenants` table and do not reference it.

**Without a sign-in there is effectively one tenant**, named `default`, because that
is what the fallback resolves to. A deployment that wants real isolation must have
an owner, or `auth.enabled: true`, and put its users in tenants.

**Tenant isolation is a `WHERE` clause, not a separate database.** Every tenant's
rows share the same tables in the same database. That is a deliberate and
ordinary design, but it means the isolation is only as good as the scoping. So a
repository method is never given a way to run unscoped, and there is no "list
everything" call for a handler to reach for by mistake.

## API operations

`POST /api/v1/embed-sessions` mints a session. `POST /api/v1/auth/login`,
`POST /api/v1/auth/logout` and `GET /api/v1/auth/me` cover the dashboard session;
`GET /api/v1/setup` and `POST /api/v1/setup/owner` create the account that owns a server;
`GET`, `POST` and `DELETE` on `/api/v1/api-keys` manage machine credentials; and
`POST /api/v1/stream-tickets` mints the single-use ticket a browser needs for the
event stream. The operator surface provisions tenants: `GET` and `POST` on
`/api/v1/tenants`, `GET`, `PATCH` (settings) and `DELETE` on `/api/v1/tenants/{id}`,
`GET` and `POST` on `/api/v1/tenants/{id}/users` plus the
disable, enable and password operations under `/api/v1/tenants/{id}/users/{userId}/`,
and `POST /api/v1/tenants/{id}/api-keys`. See the [tenant reference](/reference/api/tenants/)
for the full surface, the [HTTP API reference](/reference/api/), and the
[embedding guide](/guides/embedding/) for a worked integration.

## Source

`internal/embed/embed.go` (the token format, `Session`, `Scope`, `Allows`,
`MatchesOrigin`, the lifetime constants), `internal/api/middleware/embed.go`
(`permits` and its default-deny arm), `internal/auth/` (`Principal`, sessions,
tickets, API keys), `internal/api/middleware/auth.go` (the gate and the public
operations), `internal/api/handlers/tenants.go` (the resolver's precedence),
`internal/api/handlers/admin.go` (the operator provisioning surface and its
`operatorOnly` gate), `internal/repository/workflows.go` (`TenantScope`), `sdk/src/browser.ts`
(`mountWorkflowEditor` and the handshake).
