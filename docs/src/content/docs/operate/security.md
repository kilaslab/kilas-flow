---
title: Security
description: Set up a safe server, and know what KilasFlow protects and what it leaves to you.
sidebar:
  order: 4
---

## Before you let others in

1. **Create the owner account** ([how](/start/install/)), and serve the port over HTTPS.
2. **Set `KILASFLOW_ENCRYPTION_KEY`.** Keep a copy away from the server and its backups. A
   backup with the key beside it gives away every credential.
3. **Set `server.public_url`** to the address people use.
4. **Leave `outbound.allow_private_networks` off.** Name the internal services that workflows
   may reach in `outbound.allowed_private_endpoints`, one `host:port` at a time.
5. **Decide who may call your webhooks.** With `webhook.require_auth: true`, a trigger that
   does not check its callers answers `403`.
6. **Hide nodes your customers must not have** with
   [`nodes.deny`](/guides/tenant-scoped-nodes/#allowing-or-denying-built-in-nodes). Nodes
   that read the server's files (`files.root`) and run coding agents (`codingagent.mode`)
   are off until you set those. Read [Coding Agent](/guides/coding-agent/) before you do.
7. **Give KilasFlow [a schema of its own](/operate/deploy-for-saas/#a-schema-of-its-own)** if
   it shares a database with another application.

## Who can use the server

A new server belongs to whoever creates the owner account. Until then it answers only its
health checks and the page that creates the account. Afterwards everything under `/api/v1`
needs a dashboard session, an API key or an embed token.

Creating the owner takes the [setup code](/start/install/#the-setup-code) from the server's
log. In the first hour of a new server, a browser on the same computer does not need it,
unless `server.public_url` is set.

:::caution[Tunnels make visitors look local]
A TCP tunnel, `ssh -R`, or a small proxy that adds no `X-Forwarded-For` can make a stranger
look like somebody on the same computer. Create the owner before you publish a server
through one, or set `server.public_url` first. Then everybody needs the code.
:::

[`auth.enabled`](/operate/configuration-reference/#authenabled) overrides this:

| Value | Effect |
| --- | --- |
| `auto` (default) | As above. A server that ran without a sign-in before 0.2.0 [still does](/operate/upgrades/#a-server-that-ran-without-a-sign-in). |
| `true` | Always asks for a sign-in or a key. |
| `false` | Never asks. Everyone who can reach the port is an administrator. Use it only behind something that decides who gets in, and never with several tenants. |

An embed token narrows a request to one workflow and some scopes. On a server without a
sign-in, a request without a token still has full access.

Webhooks, API endpoints, forms and chats of active workflows are public whatever you set
here. Each trigger has [authentication of its
own](/concepts/webhooks/#authentication-on-the-way-in).

AI agents connect at `/mcp`. It answers only [keys with
scopes](/operate/tenants/#scoped-api-keys) and [apps that signed
in](/guides/connect-an-ai-agent/), and nobody on a server without a sign-in.

Over plain HTTP, others on the network can read the session cookie. Behind a proxy that
ends HTTPS, send `X-Forwarded-Proto` or set `server.public_url` to the `https://` address.
KilasFlow then uses a cookie that only travels encrypted.

A server that asks nobody to sign in answers a browser over plain HTTP only under its own names:
an IP address, `localhost`, a name without a dot or for private networks such as `nas.local`, and
the one in [`server.public_url`](/operate/configuration-reference/#serverpublic_url). Any other
gets a `403`, because a site can have its own name point at your server. If you open yours by
another name, put that in `server.public_url`. A server upgraded from 0.1.0 only warns in its log.

A page of another site cannot change anything with your session. The server answers such a
request with `403`, also on a server without a sign-in. A program in a browser on another
origin sends an API key and has to be in
[`embed.allowed_origins`](/operate/configuration-reference/#embedallowed_origins).

Do not open webhooks with basic authentication in the browser you use for other workspaces'
webhooks. A browser sends a password it knows for one address under `/webhook/` to the others
too, and their workflows can read it.

## What KilasFlow protects

### Outbound requests

A workflow cannot reach private networks, loopback or a cloud metadata service. This holds
for HTTP requests and for SQL connections. `outbound.allowed_hosts` limits workflows to the
hosts you name. It then has to list every host they need, mail servers and OAuth token
addresses included.

### Credentials

- Credentials are encrypted with AES-256-GCM, and each one opens only in its own row.
  [Key rotation](/operate/key-rotation/) has the details.
- The API never returns a stored secret. An edit that sends a secret to another server, or
  allows more domains, answers `422` until the secrets are [entered
  again](/concepts/credentials/#moving-a-credential-needs-its-secrets-again).
- Only the browser that pressed **Connect** can finish a Google or OAuth2 sign-in, and only
  once.
- Expressions read no server variable except those under
  [`KILASFLOW_WORKFLOW_ENV_`](/operate/configuration/#variables-in-workflows).

:::caution[People who build workflows can read secrets]
Somebody who can edit and run workflows can send a credential to a host of their own, unless
the credential has **Allowed hosts**. Set them. [Safety
boundaries](/concepts/safety-boundaries/#what-is-not-defended) says more.
:::

### Databases and files

- A database credential that points at KilasFlow's own database is refused, on SQLite and on
  PostgreSQL.
- SQLite credentials open files only in the tenant's own directory below `sql.sqlite_root`.
  Keep that directory on a volume that only KilasFlow writes to. Never set
  `sql.sqlite_unconfined` on a server whose tenants don't trust each other.

### Webhooks and approvals

- A webhook address holds 16 random bytes, and a wrong one always gets the same `404`. That
  is all that protects a trigger without authentication.
- A page that a workflow returns runs [in a
  sandbox](/concepts/webhooks/#responses-render-sandboxed). Its scripts cannot act as the
  signed-in user.
- A link that approves or continues a run works once and until its deadline. An embedded
  editor cannot answer an approval.

### Embedding

Only pages in `embed.allowed_origins` can show the editor, and an empty list allows none. A
session token lasts 15 minutes by default (`embed.session_ttl`) and 30 at most.

### Node packs

A node pack is somebody else's code for all your tenants, so no API call installs one. An
operator does it on the server with [`kilasflow pack
install`](/reference/cli/#kilasflow-pack-install-uninstall-and-list) after approving the
manifest's SHA-256. Let only the operator write to `packs.dir`, mount it read-only in the
containers, and give every process the same one. Somebody who can write there can replace a
pack and its checksum.

## What you have to protect

**Backups and database dumps hold what callers sent, in plain text.** That includes request
headers, cookies and bodies, and the answers your workflows gave. The API, the live events
and the editor replace secrets in them with `[redacted]`, but the database does not. The one
exception is the secret that a Header Auth trigger checked. Handle these files as you would
credentials, and use the API to hand run data to somebody.

## What isolates, and what does not

Tenants share the same tables and the same process. Every query asks for one tenant's rows,
so another tenant's workflow looks as if it does not exist. [What separates
tenants](/concepts/tenancy-and-embedding/) has the details.

A table prefix isolates nothing. To keep your application and KilasFlow out of each other's
tables, use [a schema and a role](/operate/deploy-for-saas/#a-schema-of-its-own). KilasFlow
can only stop its own SQL nodes from reading its tables.

[Safety boundaries](/concepts/safety-boundaries/) says what confines the code that workflows
run.

## The key from a secrets manager

The server can read its encryption key from HashiCorp Vault (KV v2) at startup instead of
from the environment. Set all three:

| Setting | Value |
| --- | --- |
| `secrets.manager_addr` | Vault's address, such as `https://vault.internal:8200` |
| `secrets.manager_token_env` | The name of the variable that holds the Vault token |
| `secrets.master_key` | The path of the key below Vault's `secret/` mount, such as `prod/master-key` |

The secret at that path holds the key in a field named `value`.

If Vault is on a private address, add it to `outbound.allowed_private_endpoints`. The server
refuses to start when it cannot reach Vault.
