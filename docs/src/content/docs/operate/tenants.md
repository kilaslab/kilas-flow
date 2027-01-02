---
title: Tenants and API keys
description: Make a tenant for each customer, with a first user and a key that can only do what you allow.
sidebar:
  order: 5.5
---

A **tenant** is one customer in KilasFlow, with its own workflows, credentials, runs and
accounts. If you serve only yourself, skip this: everything is in a tenant named `default`.

## The operator credential

Only the **operator key** can create tenants. You make it yourself and put it in the
server's environment:

```sh
# kfa1_<hex prefix>_<secret>
export KILASFLOW_AUTH_OPERATOR_KEY="kfa1_$(openssl rand -hex 6)_$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')"
```

Restart the server. It logs `registered the operator API key`. With a key in another shape it
refuses to start.

- The key works from the first start, before the server has an owner.
- The server has to ask for a sign-in. Without one, every operator route answers
  `403 this endpoint is reserved for the operator`, also to the operator key.
- A signed-in user cannot act as the operator, whatever their tenant.
- To replace the key, change the variable, restart, and delete the old key with
  `DELETE /api/v1/api-keys/{id}`. Until you delete it, the old one keeps working, even if you
  empty the variable.

On a server that only your backend uses, also set `KILASFLOW_AUTH_ENABLED=true`. That closes
the page that creates the owner. To have a dashboard account as well, set
[`KILASFLOW_AUTH_BOOTSTRAP_EMAIL` and `KILASFLOW_BOOTSTRAP_PASSWORD`](/start/install/#without-a-browser).

## Create a customer

Your backend makes three calls:

```sh
BASE=http://127.0.0.1:8080
OP="Authorization: Bearer $KILASFLOW_AUTH_OPERATOR_KEY"

# 1. The tenant. You choose the ID: a-z, 0-9, _ and -, starting with
#    a letter or digit. A taken one answers 409.
curl -X POST "$BASE/api/v1/tenants" -H "$OP" -H 'content-type: application/json' \
  -d '{"id":"acme","name":"Acme"}'
# → 201 {"id":"acme","name":"Acme","createdAt":"…","userCount":0}

# 2. A dashboard account. No other account on the server may have the same email.
curl -X POST "$BASE/api/v1/tenants/acme/users" -H "$OP" -H 'content-type: application/json' \
  -d '{"email":"dev@acme.example","name":"Dev","password":"…"}'
# → 201 {"id":"usr_…","tenantId":"acme","email":"…","createdAt":"…"}

# 3. The API key your backend uses for this customer.
curl -X POST "$BASE/api/v1/tenants/acme/api-keys" -H "$OP" -H 'content-type: application/json' \
  -d '{"label":"acme backend"}'
# → 201 {"id":"…","prefix":"…","label":"acme backend","token":"kfa1_…","createdAt":"…"}
```

Store the `token` from step 3. Nobody can read it again. The account in step 2 is optional.

With the SDK:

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
// key.token is shown exactly once
```

The [API reference](/reference/api/tenants/) has the other calls: list and read tenants,
disable and enable an account, and set a password. Disabling an account ends its sessions.
[Deleting a tenant](/operate/tenant-deletion/) has a page of its own.

## What a tenant's key can reach

This key can do everything in its own tenant and nothing in another. A workflow of another
tenant answers `404`, as if it did not exist, and the operator routes answer `403`.

## Scoped API keys

Give a program that needs less a key with scopes. Create it with the tenant's own key:

```sh
curl -X POST "$BASE/api/v1/api-keys" -H "Authorization: Bearer $ACME_KEY" \
  -H 'content-type: application/json' \
  -d '{"label":"etl runner","scopes":["workflow:run"],"workflowId":"wf_…"}'
```

| Scope | Allows |
| --- | --- |
| `workflow:read` | Read workflows, their versions, webhooks and exports. Validate and convert documents. Read runs and their files, the node list, and the names of credentials. |
| `workflow:write` | Create, save, duplicate and restore workflows. Write schedules and variables. Includes `workflow:read`. |
| `workflow:run` | Run workflows, retry and cancel runs, call published tools. Includes `workflow:read`. Running an unsaved draft also needs `workflow:write`. |
| `workflow:activate` | Switch workflows on and off: the one in `workflowId`, or else only the ones made with this key. Those also go on [staging](/concepts/api-endpoints/#staging), and back. Includes `workflow:read`. |
| `datastore:read` | List and export data tables, read their rows and files. |
| `datastore:write` | Insert, update and delete rows, import CSV, upload and clear files. Includes `datastore:read`. |

- **`workflowId`** limits the key to one workflow. Others answer `404`, and lists of the whole
  workspace answer `403`.
- Without `workflowId`, `workflow:read` also covers schedules, variables, published endpoints
  and tools, usage, the overview and the notification log.
- When a person adds something the key may not use, such as an Execute Command node or a
  credential without **Allowed hosts**, a person has to switch that version on. The version
  that was running keeps running.
- **`expiresAt`** (RFC 3339) ends the key at that time.
- A scoped key reads a waiting run without its `resumeUrl` and `approvalUrl`.

Everything else needs the tenant's full key:

- publishing a revision, importing and deleting workflows, and deleting runs
- saving and testing credentials
- changing a data table's columns
- creating keys and embed sessions
- publishing events, host metadata and the live event feeds

To replace any key, create the new one, move your program to it, and delete the old one with
`DELETE /api/v1/api-keys/{id}`. That works at once and cannot be undone.

## 401 and 403

| Status | Meaning | What to do |
| --- | --- | --- |
| `401` | No credential, or one that is unknown, revoked or expired. The answer does not say which. | Get a new credential. |
| `403` | The credential is good, but not for this. | Use a key with the right scope, or the operator key. |

Retrying the same request helps with neither.

## Tenant settings

Change a customer's limits while the server runs. This is how you sell plans:

```bash
curl -X PATCH "$KILASFLOW_URL/api/v1/tenants/acme" \
  -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"settings":{"limits":{"maxActiveWorkflows":25,"maxConcurrentExecutions":4}}}'
```

```ts
await client.updateTenant("acme", { settings: { rateLimit: { runPerMinute: 30 } } });
```

The fields you send are merged into what is stored, and `null` removes a field or a whole
section. Only the operator key can do this, so a customer cannot raise their own limits.
`GET /api/v1/tenants/{id}` returns the current `settings`.

### Limits

`0` or no value means the server's own setting applies.

| Field in `limits` | Highest value | Without it | At the limit |
| --- | ---: | --- | --- |
| `maxActiveWorkflows` | 100,000 | No limit | Activating another answers `409` with `active_workflow_limit_reached` |
| `maxConcurrentExecutions` | 10,000 | No limit | Further runs wait in the queue |
| `maxExecutionsPerMonth` | 1,000,000,000 | No limit | The customer's workflows [start no more runs](#runs-per-month) until the next month |
| `maxDatastores` | 100,000 | `datastore.max_datastores_per_tenant` | Creating a data table is refused |
| `maxRowsPerDatastore` | 1,000,000,000 | `datastore.max_rows_per_datastore` | Inserting a row is refused |
| `maxChatMemoryMessages` | 100,000,000 | `ai.max_memory_messages_per_tenant` | The oldest Simple Memory conversations are deleted |

- Lowering a limit stops new ones only. Active workflows stay active, and tables and rows
  stay.
- `maxConcurrentExecutions` counts across all processes, and a sub-workflow shares its
  parent's place. It also sends the customer's *Automatic* [API
  endpoints](/concepts/api-endpoints/#durable-or-fast) through the queue, which is slower.
  *Fast* endpoints never wait in the queue: each process holds them to the same number.
- `maxChatMemoryMessages` deletes whole conversations, the one written longest ago first. It
  does not count Postgres or Redis Chat Memory.

### Runs per month

`maxExecutionsPerMonth` is for a plan that includes a number of runs. Months are in UTC.

- Every run that a trigger started counts, whether it succeeded or failed, in the month it
  ends. Sub-workflows and runs started by hand, in the editor or with
  `POST /workflows/{id}/run`, don't count and always run.
- Runs in progress go on to their end. A run that waits for an answer or an approval still
  gets it.
- Webhooks, forms, API endpoints, events and tool calls answer `429` with the code
  `monthly_execution_limit_reached`, and without `Retry-After`. Some services turn a webhook
  off after days of errors, so check it there when runs start again.
- Schedules skip their times. Polling triggers and message queues leave what is new where it
  is, and take it once there are runs again, as far as the service still has it: Telegram
  keeps updates for 24 hours, Kafka often keeps messages for 7 days, and a feed shows only
  its newest entries.
- A polling trigger is still looked after about once an hour, without taking anything new. A
  login that is refused meanwhile shows on the trigger beside the limit (`ownProblem` in
  `GET /workflows/{id}/triggers`).
- The limit can be passed by the runs that start while the last ones are counted, by a few
  more when several servers start runs at the same moment, and by what one poll finds. So
  bill by `used`, not by the limit. A customer never gets fewer runs than the limit.

A higher limit works within a few seconds. The customer sees why nothing starts on the
triggers in the editor, and `monthlyLimit` in the [usage](#what-a-tenant-used) has the
numbers:

```json
"monthlyLimit": { "limit": 5000, "used": 4120, "reached": false, "resetsAt": "2027-01-01T00:00:00Z" }
```

### Rates

| Field in `rateLimit` | Replaces | Values |
| --- | --- | --- |
| `runPerMinute` | `ratelimit.run_per_minute` | 1 to 1,000,000 |
| `webhookPerMinute` | `ratelimit.webhook_per_minute` | 1 to 1,000,000 |
| `eventsPerMinute` | `ratelimit.events_per_minute` | 1 to 1,000,000 |

### Nodes

These lists are added to the server's `nodes.allow`, `nodes.deny` and `nodes.grant`:

| Field in `nodes` | Effect |
| --- | --- |
| `allow` | The customer sees only the built-in nodes on the combined list, and the triggers the engine needs |
| `deny` | Hides built-in nodes. It wins over `allow`. |
| `grant` | Gives the customer a node that is kept to the server's own workspace: `kilasflow.executeCommand`, which [runs programs on your server](/guides/execute-command/#give-it-to-a-customers-workspace) |

A workflow with a hidden node is refused with `node.not_available`. See [Nodes for one
tenant](/guides/tenant-scoped-nodes/#allowing-or-denying-built-in-nodes).

### Notifications and API reference

- `notifications` holds the `url` that the customer's [notifications](/operate/notifications/)
  go to, and the `events` to send. The default is `execution.failed`.
- `endpoints.publicDocs: true` publishes the [reference of the customer's API
  endpoints](/concepts/api-endpoints/#openapi-and-docs) at `/endpoints/<handle>/docs` and
  `/endpoints/<handle>/openapi.json`. Without it both answer `404`.

### When a change takes effect

Limits apply as soon as the request answers. The rest, and the count of *Fast* runs, can take
5 seconds to reach every process.

A request with a mistake changes nothing. Each entry in `errors[]` names the field and has
one of these codes:

| Code | Status | Meaning |
| --- | --- | --- |
| `tenant_settings_unknown_key` | 422 | The server does not know this section or field |
| `tenant_settings_invalid` | 422 | The value has the wrong type or is out of range |
| `tenant_settings_conflict` | 409 | The settings changed at the same time. Read them again and retry. |

## What a tenant used

Read a customer's usage to bill them or to check a plan. It has runs by trigger and result,
node runs, run time, and model calls and tokens by model:

```sh
curl "$BASE/api/v1/tenants/acme/usage?from=2026-11-01&to=2026-11-30&granularity=month" -H "$OP"
```

`granularity` is `day` (the default), `month` or `total`, and days are in UTC. The SDK has
`client.getTenantUsage("acme", { granularity: "month" })`, and the command line has
`kilasflow tenant usage acme --granularity month`. The customer reads their own figures at
`GET /api/v1/usage`.

Deleting runs or workflows does not change the figures. Deleting the tenant removes them, so
read them first.

## How your users sign in

Dashboard accounts have an email and a password, and a session lasts 12 hours
(`auth.session_ttl`). There is no single sign-on: no OIDC, SAML or LDAP.

Your customers' users need no account here. Let your product sign them in, and have your
backend create an [embed session](/guides/embedding/) for them.
