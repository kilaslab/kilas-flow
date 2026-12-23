---
title: What separates tenants
description: What one customer of your install can see and use of another, and what an embedded editor may touch.
sidebar:
  order: 7
---

A **tenant** is one customer inside your KilasFlow install. Each request belongs to one
tenant and finds only that tenant's data. Anything else answers `404`, as if it did not exist.

:::caution[It needs a sign-in]
A server that asks nobody to sign in has one tenant, `default`, and every caller is its
administrator. [Create an owner](/operate/security/#who-can-use-the-server) before you add
customers.
:::

[Tenants and API keys](/operate/tenants/) shows how to create tenants and their keys.

## What is separate and what is shared

| | Between tenants |
| --- | --- |
| Workflows, runs, credentials, variables, schedules, data tables, files | Separate. They share database tables, and every query asks for one tenant's rows. |
| SQLite files, files on disk | Separate folders |
| JavaScript workers | Separate processes |
| Worker places | Shared. A free worker takes the oldest run of the tenant with the fewest runs in progress. |
| Nodes and node packs | Shared, unless you [hide some](/guides/tenant-scoped-nodes/) |
| The list of credential types | Shared, with the types your packs declare |
| Server settings | Shared. A few have [a setting per tenant](#tenant-settings-versus-deployment-configuration). |

There is no separate database for each tenant. If two customers need one, run two servers.

One tenant can still slow down the others with a few long runs. Limit its runs at once with
[`maxConcurrentExecutions`](/operate/tenants/#limits).

:::caution[Redis Chat Memory]
Never let tenants share a Redis database for [Redis Chat
Memory](/concepts/safety-boundaries/#redis-chat-memory). They can read and delete each other's
conversations.
:::

## Which tenant a request belongs to

What the request signs in with decides, in this order:

| Credential | Where it goes | How long it works |
| --- | --- | --- |
| Embed token (`kfe1.…`) | `X-KilasFlow-Embed`, or `Authorization: Bearer` | 15 minutes, 30 at most |
| Stream ticket (`kft1…`) | `?ticket=` on `GET /executions/{id}/events` | Once, within 30 seconds |
| API key (`kfa1_…`) | `Authorization: Bearer` | Until you revoke it or it expires |
| Dashboard session (`kfs1…`) | Cookie | 12 hours, set by `auth.session_ttl` |

An embed token wins when a request carries both, because it allows less.

Without any of these, `/api/v1` answers only `/health`, `/ready`, `/auth/login`,
`/auth/logout`, `GET /setup` and `POST /setup/owner`. Webhooks, API endpoints and hosted chats
are outside `/api/v1`. There the address decides the tenant.

API keys are stored as SHA-256 hashes, and passwords with PBKDF2-SHA256 at 600,000 iterations.

## What an embed session may do

Your backend decides that a user may edit something, and creates a session for it. The token
only takes rights away: it names one workflow, one data table or one folder, what the page may
do with it, and one website.

- The [embed permit table](/reference/api/embed-permits/) has the answer for each operation. An
  operation that is not in the table is refused.
- [Embed sessions](/guides/embed-sessions/) has the scopes, the lifetime and the allowed
  websites.

No session can import or delete a workflow, manage credentials, schedules or variables, create
another session or a key, or answer an approval.

## Credentials in a confined caller's document

Somebody who may edit a workflow may also change where its requests go. So KilasFlow checks what
an embed session saves, publishes, activates, restores, runs or retries:

1. **Only what it was granted.** The workflow may use the credentials, data tables and
   sub-workflows in the session's [list](/guides/embed-sessions/#confinement).
2. **No credential that may go to any host.** A node that sends requests needs a credential with
   [allowed hosts](/concepts/credentials/#where-a-credential-may-be-sent), its own or its type's.
3. **Only credential types the node declares.** An OpenAI key can't move to an HTTP Request node
   by hand.

The second rule leaves out database, SQLite and JWT credentials, a credential that a Webhook or
Form trigger only checks callers with, and disabled nodes. A disabled node still falls under the
first rule.

The refusal is a `403` that names the node and the credential's ID. To fix the second one, give
the credential allowed hosts.

A [scoped API key](/operate/tenants/#scoped-api-keys) falls under the second and third rule, and
may use any credential of its tenant. A tenant-wide key and the dashboard have only the third:
whoever holds them [can read any credential without allowed
hosts](/concepts/safety-boundaries/#what-is-not-defended).

## Tenant settings versus deployment configuration

**Deployment configuration** is the file and the environment variables. It holds for every tenant,
and a change needs a restart. **Tenant settings** hold for one tenant. The operator changes them
[over the API](/operate/tenants/#tenant-settings) while the server runs.

- Where both set the same thing, the tenant's setting wins. `null` brings the server's setting
  back.
- The `nodes` lists are added to the server's. A tenant setting can hide more nodes, and never
  brings back one that `nodes.deny` hides.
- `packs.visible_to` exists in the deployment configuration only.
