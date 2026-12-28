---
title: Deploy for a SaaS
description: Run KilasFlow beside your own application, on the same PostgreSQL server and behind the same proxy.
sidebar:
  order: 1.5
---

Run KilasFlow next to your product: on your PostgreSQL server, in a schema of its own,
and at an address of its own behind your proxy.

You need a PostgreSQL server where you can create a role and a schema, and a proxy that
can publish a second address. [Deployment](/operate/deployment/) has the other setups.

## A schema of its own

Create a role that owns one schema and has no rights outside it. On PostgreSQL 16:

```sql
CREATE ROLE kilasflow LOGIN PASSWORD 'change-me';
CREATE SCHEMA kilasflow AUTHORIZATION kilasflow;
-- The role may use the database and its own schema, and nothing else:
REVOKE ALL ON SCHEMA public FROM kilasflow;
GRANT USAGE ON SCHEMA kilasflow TO kilasflow; -- owned, so this is explicitness
```

Then point KilasFlow at that schema. The `options` part sets `search_path`, so every
table it creates goes there:

```sh
KILASFLOW_DATABASE_DRIVER=postgres
KILASFLOW_DATABASE_DSN='postgres://kilasflow:change-me@db.internal:5432/appdb?sslmode=require&options=-csearch_path%3Dkilasflow'
```

Now neither application can read the other's tables, as long as your app's role is no
superuser and has no rights on the `kilasflow` schema. This does not separate your customers from each other:
their rows share KilasFlow's tables, and [KilasFlow keeps them
apart](/concepts/tenancy-and-embedding/).

:::note
CI does not test this setup. It tests SQLite and the PostgreSQL stack in Compose.
:::

For [vector search](/guides/vector-search/), a database administrator installs pgvector in the same
schema before the first start:

```sql
CREATE EXTENSION vector SCHEMA kilasflow;
```

If the database already has the extension in another schema, KilasFlow cannot find it and does not
start. Use a separate database then.

A database of its own, with the same kind of role, is cleaner still. Backups, restores
and upgrades then never touch your app's data.

### If you can't create a schema

Give KilasFlow's tables a prefix:

```sh
KILASFLOW_DATABASE_TABLE_PREFIX=kflow_
```

Every table and index then starts with it, such as `kflow_workflows`. It takes lowercase
letters, digits and underscores, ends in an underscore, and has at most 16 characters. Set
it before the first start: the server refuses to start with another prefix than the
database already has.

:::caution[A prefix isolates nothing]
It prevents name collisions. Your application's role can still read every credential
(encrypted) and every run in `kflow_` tables.
:::

## Behind your proxy

KilasFlow needs an origin of its own, such as `flows.example.com` or a separate port. It
cannot run below a path such as `example.com/flows/`. [Installation](/start/install/#on-a-server)
has the proxy configuration for Caddy and nginx.

Let these paths through:

| Who calls | Paths |
| --- | --- |
| Browsers: the dashboard, your pages with the embedded editor, the [chat widget](/guides/chat-widget/) | `/`, `/docs`, `/api/v1/*`, `/embed/*`, `/chat-widget/*`, `/oauth/callback` |
| Webhook senders, and people who open a hosted form or chat | `/webhook/{opaque-route}` |
| Callers of your customers' [API endpoints](/concepts/api-endpoints/) | `/endpoints/{handle}/*` |
| People who open a link to approve or continue a run | `/resume/{token}`, `/approve/{token}`, `/form-waiting/{token}` |
| Your orchestrator | `/api/v1/health`, `/api/v1/ready` |

Then set two addresses:

- `server.public_url` (`KILASFLOW_SERVER_PUBLIC_URL`) is the address browsers load KilasFlow
  from, without a trailing slash. Webhooks are registered with it. If it is empty and your
  proxy rewrites `Host`, embedded editors load, but every save and run answers `403`.
- `embed.allowed_origins` (`KILASFLOW_EMBED_ALLOWED_ORIGINS`) lists every origin your pages
  come from, with scheme, host and port. Wildcards do not work, so list staging and
  `http://localhost:5173` separately. Empty means nobody can embed the editor.

If your own pages send a Content-Security-Policy, allow KilasFlow's origin in `frame-src`.
KilasFlow sends its own framing policy for `/embed/*` from the list above, and only its own
origin may frame the dashboard.

## Roles and sizing

[Roles](/operate/deployment/#roles) says when to split the API from the workers. Each
process keeps its own database connections: `execution.max_concurrent` plus 5, at least 4
and at most 50. `database.max_open_conns` sets another number. Beside them it listens for
news on 2 more, and a `both` process on 4.

| Processes | `execution.max_concurrent` | Connections each | In total |
| --- | --- | ---: | ---: |
| 1 `both` | 10 (default) | 19 | 19 |
| 1 `api`, 2 `worker` | 10 | 17 | 51 |
| 1 `api`, 4 `worker` | 10 | 17 | 85 |
| 1 `api`, 4 `worker`, `max_open_conns=10` | 10 | 12 | 60 |

PostgreSQL allows 100 connections by default (`max_connections`), and your app uses them
too. Add everything up before you add workers.

Workflows that query PostgreSQL or MySQL open connections of their own, up to
`sql.pool_connections` (default 10) for each credential in each process. Count those as
well if a credential points at the same server.

### Shared files

Every process needs the same `binary.root`, on a volume they share. An `api` process
stores the files that come with a chat message, and a worker reads them.

Two installations with different databases must never share a `binary.root`, not even
production and a staging copy of it. Each deletes the chat files of runs that its own
database does not have, once they are an hour old.

## Many customers on one server

Each customer is a [tenant](/operate/tenants/). These limits keep one from slowing down
the others:

| Setting | Default | What happens at the limit |
| --- | ---: | --- |
| `ratelimit.webhook_per_minute` | 600 | Webhook deliveries get `429` with `Retry-After` |
| `ratelimit.run_per_minute` | 120 | Runs, retries and tool calls over the API get `429` |
| `ratelimit.events_per_minute` | 600 | Published events get `429` |
| `execution.max_queued_per_tenant` | 10,000 | Deliveries and tool calls get `429` until the queue shrinks |
| `execution.max_consumers_per_tenant` | 50 | Further [message queue](/guides/message-queues/) triggers wait |
| `ai.max_memory_messages_per_tenant` | 100,000 | The customer's oldest agent conversations are deleted |

All of them count for each tenant. With several `api` or `both` processes, set
`ratelimit.store: database`, or each process allows the full rate.

Workers take the oldest run of the customer with the fewest runs in progress, so one
customer's burst uses only what the others leave free. To sell plans, set
`limits.maxExecutionsPerMonth`, `limits.maxConcurrentExecutions`,
`limits.maxActiveWorkflows` and the rates for each tenant in its [settings](/operate/tenants/#tenant-settings).

Raise `execution.max_concurrent` or add workers when `kilasflow_executions_running` stays
near `kilasflow_execution_worker_capacity` on the [metrics endpoint](/operate/metrics/).

Two nodes need attention:

- **Redis Chat Memory** uses the session key as the Redis key. Customers who share a Redis
  database can read each other's conversations. Give each customer a database or an ACL
  user of their own, and put a
  [prefix in the Session key](/concepts/safety-boundaries/#redis-chat-memory).
- **Community nodes** run in the [JavaScript sidecar](/operate/javascript-sidecar/), with
  one Node.js process for each tenant and `sidecar.max_processes` (default 16) at once. The
  next one waits. It is off by default.

## Backups and upgrades

- Back up the database and the data directory, and keep the keys somewhere else. Follow
  [Backup and restore](/operate/upgrades/#backup-and-restore-postgresql).
- Pin the image and the SDK to the same exact version, such as
  `ghcr.io/kilaslab/kilasflow:v0.1.0` with `@kilaslab/flow-sdk` `0.1.0`.
- Stop every process before you start a new version. [Upgrading](/operate/upgrades/#upgrading)
  has the steps.

## A customer's life

1. **Create.** Your backend [creates the tenant and its first API
   key](/operate/tenants/#create-a-customer) with the operator key. There is no sign-up
   endpoint.
2. **Use.** Your backend checks what the user may open, and creates an [embed
   session](/guides/embedding/) for each page load.
3. **Delete.** `DELETE /api/v1/tenants/{id}` removes the customer and all their data.
   [Deleting a tenant](/operate/tenant-deletion/) says what stays elsewhere.
