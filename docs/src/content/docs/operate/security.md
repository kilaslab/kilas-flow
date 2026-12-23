---
title: Security
description: What KilasFlow protects, what it doesn’t, and what you have to set up yourself.
sidebar:
  order: 4
---

## Who can use the server

**A new server belongs to whoever creates its owner account.** Until somebody has,
it answers its health, its readiness and the page that creates the account, and
nothing else. From then on everything under `/api/v1` takes a dashboard session, an
API key or an embed token. There is nothing to configure and no key to make first.

The account can be created once. When two requests arrive together, on one process
or on two, one of them gets the server and the other a `409`.

Creating it takes the **setup code** that the server prints in its log. The person
at the computer the server runs on is spared it for the first hour of a new server:
that takes a loopback connection to a loopback address that comes straight from a
browser, and no `server.public_url`. A web proxy on the same computer, such as nginx,
Caddy, HAProxy or Apache, is told apart by what it does to a request, with its usual
settings and also where they add no header. Whoever comes through one needs the code. In a container the server cannot see how its port
is published, so `compose.yaml` tells it in
[`server.published_on`](/operate/configuration-reference/#serverpublished_on).
Everybody else needs the code, and so does everybody on a server that has been in
use.

:::caution[Publishing a server before it has an owner]
Some things on the same computer make their visitors look like local ones: what passes
whole connections on, such as a TCP tunnel or `ssh -R`, and a proxy that adds no
`X-Forwarded-For` and keeps its connections open the way a browser does, such as a
small one in Node or Python. Create the owner before you
publish a server through one, or set `server.public_url` first: then everybody needs
the code.
:::

**A server that ran without a sign-in before 0.2.0 still does** after the upgrade,
because locking out the people who use it would be worse than leaving it as it was.
Everyone who can reach its port is an administrator. The log says so at every start
and the dashboard shows an invitation, until somebody with the setup code [creates
the owner account](/operate/upgrades/#a-server-that-ran-without-a-sign-in). An API
key that anybody made before then keeps full access: look through **Settings**, **API
keys**, and remove those you don't know.

[`auth.enabled`](/operate/configuration-reference/#authenabled) overrides all of
this. `true` always asks for a credential. `false` never does: use it only where
something in front of KilasFlow decides who gets in, and never on a server that has
tenants.

Webhooks, API endpoints, forms and chats of active workflows are public addresses
whatever this section says; each trigger has [authentication of its
own](/concepts/webhooks/#authentication-on-the-way-in).

An embed token **restricts** a request to a single workflow and a set of scopes. It
never adds a right, and on a server without a sign-in a request that carries none
has full access.

Over plain HTTP the sign-in works too, with a cookie that is not protected against
others on the network. Over HTTPS the browser gets one that never leaves the
encrypted connection. A proxy that ends HTTPS should send `X-Forwarded-Proto`, or
`server.public_url` should hold the `https://` address, so that KilasFlow knows and
reads no other cookie.

## Before anyone else can reach it

1. **Create the owner account** ([how](/start/install/)), so that everybody has to
   sign in, and serve the port over HTTPS.
2. **Set `KILASFLOW_ENCRYPTION_KEY`** and keep a copy away from the server and
   its backups: with the key beside it, a backup gives away every credential.
3. **Set `server.public_url`** to the address people use.
4. **Keep the network guard on.** Leave `outbound.allow_private_networks` off,
   and list the internal services workflows may reach in
   `outbound.allowed_private_endpoints`.
5. **Decide who may call your webhooks.** `webhook.require_auth: true` refuses
   any trigger that does not check its callers.
6. **Take away what your tenants must not have.** `nodes.deny` hides built-in
   node types ([how](/guides/tenant-scoped-nodes/#allowing-or-denying-built-in-nodes)).
   The nodes that read the server's files (`files.root`) and run coding agents
   (`codingagent.mode`) are off until you set those. Read the
   [Coding Agent](/guides/coding-agent/) page before you do.
7. **Use PostgreSQL privileges, not a prefix,** when the database is shared with
   another application ([below](#what-isolates-and-what-does-not)).

[Safety boundaries](/concepts/safety-boundaries/) says what confines the code
your workflows run, and what does not.

## What is defended today

**Outbound requests refuse internal infrastructure by default.** The egress
policy in the `outbound` section governs every workflow HTTP request (nodes,
option loaders and trigger executors alike): private networks are refused
unless `allow_private_networks` is turned on, which is what stops a
tenant-authored URL probing the cloud metadata service or a neighbouring
internal service. `allowed_hosts` narrows further when set: it then has to name
every host workflows reach, mail servers and OAuth token addresses included. And
`allowed_private_endpoints` admits one `host:port` at a time (a loopback model
server, a test stub) without handing every request the whole internal network.
Redirects, response size and timeout are all bounded. A self-hosted operator
opts out explicitly. Never set `allow_private_networks: true` to reach one
loopback dependency; name the endpoint instead.

**Embedding fails closed.** The `embed` section's allowlist decides which
pages may host the editor, and empty means disabled entirely, even with a
signing key set. Session tokens live at most 30 minutes (default 15, set with
`embed.session_ttl`) because a token travels through a host page and sits in a
browser. The signing key is deliberately a different variable from the dashboard
auth key, so a forged value of one kind can never be presented as the other.

**The internal database has a guard, on both drivers.** A workflow database
credential naming KilasFlow's own database is refused before a socket or a file
is opened, and again at dial time: on SQLite the path and its `-wal`, `-shm` and
`-journal` siblings are resolved through symlinks and matched, and on PostgreSQL
the connection's host, port and database name are matched against the
installation's own DSN. A table prefix does not scope the refusal: anything
holding the connection can read every table under it, so the whole database is
refused however the credential spells its target.

**SQLite files are confined per tenant.** A SQLite credential's path is read
relative to `<sql.sqlite_root>/<tenant>/`, which defaults to
`./data/sqlite/<tenant>/` beside the default database and so sits inside the
same volume and backup. Absolute paths, `..` escapes, symbolic links and
non-regular files are refused. That way one tenant cannot open another's
databases, or create a file anywhere else the server can write. Keep the root on
a volume only KilasFlow writes to. Leave `sql.sqlite_unconfined` off on any
install where tenants do not trust each other: it lets every tenant name any
file the process can open, and the server warns at every boot while it is on. To
offer no SQLite credentials at all, set `sql.sqlite_root: ""`.

Opening a SQLite file is bounded by the caller's deadline even when the driver
blocks. A credential test or a node run returns, and the test's in-flight claim
is released.

**SQL targets are checked like HTTP ones.** A network database credential is
also subject to the instance egress policy: a host that resolves to loopback,
private, link-local or otherwise internal address is refused before anything
dials unless the policy explicitly allows it, and a credential carrying an
allowed-domains list reaches only the hosts on it. What the guard does not do is
police the *host application* that shares the database: it stops KilasFlow's own
SQL nodes, so a shared-database deployment still needs a dedicated schema. The
isolation section below is about the other direction.

**Credentials are sealed.** Stored credentials are encrypted at rest with
AES-256-GCM. The key is read from the environment and never from the
configuration file; without it, credential storage is disabled rather than
silently falling back to something weaker. Each payload is sealed under an
HKDF-derived key and bound to its tenant, credential id and type, so a payload
copied into another row by someone with database access does not open there.
Payloads stored by an earlier release lack that binding:
`kilasflow -reseal-credentials` upgrades the stored rows, and
`security.legacy_seals: refuse` (or rotating the key) stops a pre-upgrade copy
of one, from a dump or a backup, opening in any row. The Google Connect state is signed
with its own derived key, and a raw 32-character key is accepted with a
warning at boot. The key is rotated with a secondary key and the same reseal
pass; see [Key rotation](/operate/key-rotation/). Workflow `$env` expressions can
never reach it either: only `KILASFLOW_WORKFLOW_ENV_*` is exposed to
workflows, so a workflow can never read the DSN or the master key. An update
that leaves a credential's `allowedDomains` out keeps the stored scope, so a
client that only renames a credential cannot widen where its secret may go;
only an explicit empty list makes it unrestricted, and an update that widens
the scope must send the stored secrets again (below).

**Google Connect is bound to the browser that started it.** Starting Connect
sets an HttpOnly, SameSite=Lax nonce cookie, and the signed state carries only
the nonce's hash. The callback completes only in a browser holding the nonce,
only once (the used state is recorded in the database, so a replay is refused
on every replica), and only with the PKCE verifier derived from that nonce. An
authorize URL sent to someone else cannot put their Google account into the
sender's credential. See [Google Connect](/concepts/credentials/#google-connect).
The generic `oAuth2Api` credential's Connect runs on the same machinery, and
because its authorization and token URLs are the credential's own fields, both
pass the outbound policy: the authorization URL must be http or https and on
the host allowlist before a browser is sent to it, and token requests go
through the guarded client, which refuses private addresses at dial time,
stays on the token host across redirects and never repeats a token answer's
body in an error. See [Generic OAuth2](/concepts/credentials/#generic-oauth2).

**Testing an edit never moves a stored secret.** The unsaved-credential test
fills a redaction placeholder from storage only while the edit keeps the stored
host, port and base URL. It holds the probe to the stored scope, which the
request can narrow but never widen, and checks the named credential against the
caller's tenant before using it. No more than four credential tests run at once
per tenant, so the test endpoint cannot be fanned out into a scanner.

**Saving an edit never moves a stored secret to another server.** An update
keeps a secret it does not resend, so whoever edits a credential need not know
its secrets. An update that moves where they are sent is therefore refused with
`422`, with one error on each stored secret it does not send again (typed again
or cleared). Such an update moves a base URL, host or port to another origin
(scheme, host or port), changes a field that is part of the host its test URL
names, changes the origin of a generic `oAuth2Api` credential's access token URL
or authorization URL, or widens `allowedDomains` to admit a host the stored
scope did not. The fields are read from each type's declaration, so a node
pack's types are covered too. Such a move drops the tokens Connect stored for a
Google or OAuth2 credential. See [Moving a credential needs its secrets
again](/concepts/credentials/#moving-a-credential-needs-its-secrets-again).

**The master key can come from a manager, and credential fields can point at
one.** A stored credential field may hold an `ext://<binding>/<key>`
reference instead of a sealed secret. The reference is sealed into the row
like any secret and resolved on the Resolve path at the moment the runtime
needs it, against a manager binding that belongs to the calling tenant. A
reference authored under one tenant cannot read another tenant's binding.
Resolved values are cached in process memory with a bounded TTL, never written
to disk, and dropped when the credential or the binding changes. A Google token
refresh or Connect writes back only the tokens Google returned, so a client
secret held as a reference stays a reference. A binding names the environment
variable holding its manager token, and only a variable named
`KILASFLOW_EXTERNAL_SECRET_TOKEN_<NAME>` is accepted, both when the binding is
saved and again when it is used, so a binding can never send the database DSN or
the master key to the manager address it names. The manager leg (Vault KV v2
today) travels through the same egress policy as every workflow HTTP request: a
manager on loopback or a private network needs an `allowed_private_endpoints`
entry, never `allow_private_networks: true`. A manager that is configured but
unreachable at boot refuses startup with a named error rather than silently
disabling credential storage; a deployment that configures nothing keeps the
environment-variable key path unchanged.

**Approval waits hand out single-use resume tokens.** A suspended execution
is resumed by an unguessable per-execution token that works exactly once and
stops working at its deadline. A second call, a call for an already-answered
request, and a call past expiry are each refused with their own message. Tokens
are looked up under the caller's tenant, and resume from an embedded session is
refused: an approval decision must not arrive through a host page. The waiting
event on the live feed carries the node and the deadline, never the token and
never run data.

**Redaction is a read-surface guarantee, not a storage one.** A trigger delivery
is the caller's own data and the stored record *is* the input the run executes
on, so the execution row keeps it exactly as it arrived, headers included. An
imported workflow checking its own `headers['x-api-key']`, or reading a cookie,
sees what the caller sent rather than a placeholder. Every surface that hands a
record back redacts instead: API responses, the live event feed and the editor's
inspector pass the payload through the same rule, which normalises header names
and withholds credential keys as `[redacted]`. The node-run trace keeps
redacting on the way *in*, so a credential the runtime resolved never lands in a
node's stored input or output. What a workflow answers its caller is kept as it
was sent, because a caller waiting in another process is answered from that row.
What follows for an operator is the part worth reading twice: **a raw table dump,
a database backup or a support export carries inbound trigger headers and bodies,
and the answers sent to callers, verbatim.** Treat those files as
credential-bearing, and prefer the API over a SQL client when handing run data
to somebody else. The one header withheld before storage is the shared secret a
Header-auth trigger verified: it is stored as `[redacted]` under the name its
credential gives, whatever that name is.

**Webhook routes are unguessable rather than authenticated.** The route
segment carries 16 bytes of entropy, because this endpoint is very often
called by a third party that cannot hold a credential. Every request that
does not resolve to an active binding gets the same `404` with the same body,
so the endpoint cannot be used to enumerate which workflows exist. Individual
trigger types verify a delivery on top of that (a Telegram secret header, an
HMAC over the raw body for WAHA), and a failed check is a `401` with no run
recorded. Where being unguessable is not enough, set `webhook.require_auth` to
turn that posture into a required-credential one: it refuses any delivery to a
trigger that does not authenticate its callers with a `403` naming the workflow
(except on an API endpoint) and the fix, and the boot log states which posture
is running.

**A page a workflow returns cannot act as the instance.** Webhook answers
share the dashboard's origin, and a Respond to Webhook node writes whatever
body and headers it likes. Every webhook answer therefore carries a
`Content-Security-Policy` sandbox without `allow-same-origin`, forced over any
policy the workflow set, so a returned page's script runs in an opaque origin:
it cannot read the instance's cookies or call its API as the signed-in user.
See [responses render sandboxed](/concepts/webhooks/#responses-render-sandboxed).

**The bundled API reference makes no external requests.** The `/docs` page is
served with a strict Content-Security-Policy and its JavaScript is vendored
into the binary, so it works air-gapped and an embedding customer's traffic
never reaches a third party.

### Node packs are installed on the machine, not over the network

A node pack is third-party code and requests served to every tenant, so no API
operation, key or MCP tool installs one. Whoever can write `packs.dir` decides,
and [`kilasflow pack install`](/reference/cli/#kilasflow-pack-install-uninstall-and-list)
makes that write a checked one: the operator approves the manifest's SHA-256, the
copy is verified against it, and the server's own loader has to accept the
resulting set of packs first. Keep the directory writable by the operator only,
mount it read-only into the containers, and give every process the same one. The
loader checks each digest again at every startup, which catches an edited manifest
or module but not somebody who can rewrite `pack.sha256` too.

## What isolates, and what does not

A table prefix is a naming convention and not an isolation boundary. It keeps
KilasFlow's tables from colliding with a host application's in a shared
database; it does not keep anything from reading them. The only configuration
that genuinely isolates is KilasFlow's objects in a dedicated schema, owned
by a role with no rights on the host application's schema, with `search_path`
set on the KilasFlow connection.

Related and equally load-bearing: every stored row carries a tenant identifier
and every repository call takes a tenant scope, and the tenant is resolved from
whatever authenticated the request: an embed session first, then a signed-in
session or an API key. A row belonging to another tenant does not fail a
permission check; it does not exist. What a tenant *is*, though, is a row: an
id, a name, timestamps and a settings document only the operator credential can
change (`PATCH /api/v1/tenants/{id}`: rate limits, plan limits, the nodes it may use,
where its notifications go, and whether it publishes an API reference). Every
tenant's rows share the same tables. On a server that asks nobody to sign in, every
caller is the operator and every request resolves to the one tenant named `default`.
