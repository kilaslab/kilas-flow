---
title: Tenants and accounts
description: "Tenants, their users and their API keys, for the operator of a server."
sidebar:
  order: 15
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

Every operation here needs the operator’s key: an API key of the operator tenant. A customer’s key and a signed-in session are refused.

## List tenants

`GET /api/v1/tenants` (`list-tenants`)

Every tenant in this deployment with its account count, oldest first.

```sh
curl "$KILASFLOW_HOST/api/v1/tenants" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "items": [
    {
      "createdAt": "2026-01-02T15:04:05Z",
      "id": "string",
      "name": "string",
      "settings": {},
      "settingsVersion": 0,
      "userCount": 0
    }
  ]
}
```

## Create a tenant

`POST /api/v1/tenants` (`create-tenant`)

Adds a customer. Answers 409 if the ID is taken, so a mistyped create is never mistaken for a successful one.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"id":"acme","name":"Acme"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `id` | string, required | Stable ID; it appears in URLs and on every row scoped to this tenant. |
| `name` | string, required | Display name. Defaults to the ID. |

**Answers** `201`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "name": "string",
  "settings": {},
  "settingsVersion": 0,
  "userCount": 0
}
```

| Field | Description |
| --- | --- |
| `settings` | The tenant's settings, one object per section. A section that is absent falls back to the deployment configuration. |
| `settingsVersion` | Counts the writes that changed settings; 0 means they have never been written. |
| `userCount` | Accounts this tenant holds. |

## Read one tenant

`GET /api/v1/tenants/{id}` (`get-tenant`)

The resource the create response points at.

```sh
curl "$KILASFLOW_HOST/api/v1/tenants/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant ID. |

**Answers** `200` with the same body as [Create a tenant](#create-a-tenant).

## Update a tenant's settings

`PATCH /api/v1/tenants/{id}` (`update-tenant`)

Changes a tenant's settings.

The body's settings object is merged into the stored one section by section, as a JSON merge patch (RFC 7396): a section set to null is removed, so the tenant falls back to the deployment configuration for it; an object is merged field by field, and a field set to null is removed. A section or field this server does not accept is refused with tenant_settings_unknown_key, a value its section rejects with tenant_settings_invalid, both as 422 with one error per problem located at body.settings.\<section>.\<field>; a patch with any problem writes nothing. A write that changes the document bumps settingsVersion by one, and an unchanged one keeps it. A change applies at once on the process that served it and within 5 s on every other process. Sections this server accepts: endpoints, limits, nodes, notifications, rateLimit.

```sh
curl -X PATCH "$KILASFLOW_HOST/api/v1/tenants/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"settings":{"limits":{"maxActiveWorkflows":20}}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant ID. |

| Body field | Type | Description |
| --- | --- | --- |
| `settings` | object | A merge patch over the tenant's settings: one object per section, null to remove a section or a field. |

**Answers** `200` with the same body as [Create a tenant](#create-a-tenant).

## Delete a tenant and everything it owns

`DELETE /api/v1/tenants/{id}` (`delete-tenant`)

Deletes a customer: its executions and their payload files, workflows and their versions, credentials and secret bindings, schedules, webhook deliveries and routes, datastores and their physical tables, vector rows, accounts, keys and finally the tenant row itself.

This is irreversible, and it is reserved for the operator credential: a customer's key is refused like any other non-operator principal. The call is idempotent — repeat it until every count is zero and tenantRemoved is false, which is also how a deletion that a client timeout interrupted is resumed. An unknown id answers 200 with zero counts rather than 404: a deletion means "remove everything keyed to this id", and that has to clean up rows an earlier partial deletion or a stale embed session left behind. The operator's own tenant is refused with 409, because deleting it deletes the credential the caller is using. The tenant's keys and accounts are locked out first, so nothing can write while its rows are going, and a deletion that fails leaves it locked out — the safe direction. A failure names the step it stopped in and the same request resumes from there; the deletion also runs on past the client's own timeout, so a caller that gives up early should send the request again rather than assume it stopped.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/tenants/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant ID. |

**Answers** `200`:

```json
{
  "binaries": {
    "bytes": 0,
    "executions": 0,
    "files": 0
  },
  "datastoreTables": 0,
  "removed": {},
  "tenantId": "string",
  "tenantRemoved": false
}
```

| Field | Description |
| --- | --- |
| `binaries` | Payload files and bytes removed from disk. |
| `binaries.bytes` | Total size of the files removed. |
| `binaries.executions` | Payload directories removed, one per execution. |
| `binaries.files` | Files removed below those directories. |
| `datastoreTables` | Physical datastore tables dropped, which are not rows in a covered table. |
| `removed` | Rows removed per table; every covered table appears, including those found empty. |
| `tenantId` | The tenant this deletion removed. |
| `tenantRemoved` | Whether the tenant's own row was deleted by this call. |

## List a tenant's accounts

`GET /api/v1/tenants/{id}/users` (`list-tenant-users`)

Reads one tenant's accounts. No password hash is ever included.

```sh
curl "$KILASFLOW_HOST/api/v1/tenants/{id}/users" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant ID. |

**Answers** `200`:

```json
{
  "items": [
    {
      "createdAt": "2026-01-02T15:04:05Z",
      "disabledAt": "2026-01-02T15:04:05Z",
      "email": "user@example.com",
      "id": "string",
      "name": "string",
      "tenantId": "string"
    }
  ]
}
```

## Create an account in a tenant

`POST /api/v1/tenants/{id}/users` (`create-tenant-user`)

Creates a dashboard account that can sign in immediately. This is the path that used to be reachable only through the one-time bootstrap or a raw insert.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants/{id}/users" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"email":"ada@acme.example","name":"Ada","password":"a long password"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant the account belongs to. |

| Body field | Type | Description |
| --- | --- | --- |
| `email` | string, required | Sign-in address. Unique across the deployment, because login presents an address and nothing else. |
| `name` | string, required | Display name. |
| `password` | string, required | Hashed with PBKDF2 before it reaches the database. |

**Answers** `201`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "disabledAt": "2026-01-02T15:04:05Z",
  "email": "user@example.com",
  "id": "string",
  "name": "string",
  "tenantId": "string"
}
```

Can be missing: `disabledAt`.

## Disable an account

`POST /api/v1/tenants/{id}/users/{userId}/disable` (`disable-tenant-user`)

Stops the account signing in from the next request onwards. The row is kept so the workflows and executions it authored still have a name.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants/{id}/users/{userId}/disable" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant the account belongs to. |
| `userId` | path | string, required | Account to disable or re-enable. |

**Answers** `200` with the same body as [Create an account in a tenant](#create-an-account-in-a-tenant).

## Re-enable an account

`POST /api/v1/tenants/{id}/users/{userId}/enable` (`enable-tenant-user`)

Clears the offboarding marker, so the account signs in again with its existing password.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants/{id}/users/{userId}/enable" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant the account belongs to. |
| `userId` | path | string, required | Account to disable or re-enable. |

**Answers** `200` with the same body as [Create an account in a tenant](#create-an-account-in-a-tenant).

## Replace an account's password

`POST /api/v1/tenants/{id}/users/{userId}/password` (`set-tenant-user-password`)

Sets a new password. This is the operator's reset: the old password stops working at once, and sessions minted under it are cut loose by the account's password version.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants/{id}/users/{userId}/password" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"password":"a new long password"}'
```

| Parameter | In | Type |
| --- | --- | --- |
| `id` | path | string, required |
| `userId` | path | string, required |

| Body field | Type | Description |
| --- | --- | --- |
| `password` | string, required | Replacement password. The old one stops working immediately. |

**Answers** `200` with the same body as [Create an account in a tenant](#create-an-account-in-a-tenant).

## Mint an API key for a tenant

`POST /api/v1/tenants/{id}/api-keys` (`create-tenant-api-key`)

Mints a key on another tenant's behalf. The existing /api-keys endpoint can only mint for the caller, so without this a new tenant could be created and then never used. The token is returned exactly once and is never listed.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/tenants/{id}/api-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"label":"acme-backend"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant the key will belong to. |

| Body field | Type | Description |
| --- | --- | --- |
| `label` | string, required | How the key will be recognised later. |

**Answers** `201`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "expiresAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "label": "string",
  "prefix": "string",
  "scopes": [
    "string"
  ],
  "token": "string",
  "workflowId": "string"
}
```

Can be missing: `expiresAt`, `scopes`, `workflowId`.

| Field | Description |
| --- | --- |
| `scopes` | Absent on a tenant-wide key; present on an agent token. |
| `token` | The full key. Shown once and never again. |

## Get a tenant's usage

`GET /api/v1/tenants/{id}/usage` (`get-tenant-usage`)

The same report as get-usage, for any tenant, so a host can bill each of its customers from one credential.

An unknown or deleted tenant answers zeros: a tenant's ledger is removed with the tenant, so read it before deleting one you still have to bill. Every execution is metered once, in the same transaction that ends it, into a ledger kept apart from the executions: retention, deleting a run or deleting a workflow never changes what was metered. A day is the UTC date the execution ended on. Model calls and tokens are read from the call logs of the execution's AI nodes; a provider that reports no usage adds calls with zero tokens. Runs still queued, running or waiting are not in the ledger yet.

```sh
curl "$KILASFLOW_HOST/api/v1/tenants/{id}/usage" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Tenant ID. |
| `from` | query | string | First UTC day, inclusive (YYYY-MM-DD). Defaults to the first day of the current month. |
| `to` | query | string | Last UTC day, inclusive (YYYY-MM-DD). Defaults to today. At most 400 days after from. |
| `granularity` | query | string | Group by UTC day, by UTC month, or into one total. One of `day`, `month` or `total`. |

**Answers** `200`:

```json
{
  "executions": [
    {
      "durationMs": 0,
      "executions": 0,
      "nodeRuns": 0,
      "period": "string",
      "status": "string",
      "trigger": "string"
    }
  ],
  "from": "string",
  "granularity": "day",
  "models": [
    {
      "calls": 0,
      "completionTokens": 0,
      "model": "string",
      "period": "string",
      "promptTokens": 0,
      "totalTokens": 0
    }
  ],
  "monthlyLimit": {
    "limit": 0,
    "reached": false,
    "resetsAt": "2026-01-02T15:04:05Z",
    "used": 0
  },
  "to": "string",
  "totals": {
    "cancelled": 0,
    "completionTokens": 0,
    "durationMs": 0,
    "executions": 0,
    "failed": 0,
    "modelCalls": 0,
    "nodeRuns": 0,
    "promptTokens": 0,
    "succeeded": 0,
    "totalTokens": 0
  }
}
```

Can be missing: `monthlyLimit`.

| Field | Description |
| --- | --- |
| `executions` | Executions by period, trigger and final status, ordered by period, then trigger, then status. |
| `from` | First day of the range, inclusive, as a UTC date. |
| `granularity` | How the rows are grouped. One of `day`, `month` or `total`. |
| `models` | Model calls by period and model name, ordered by period, then model. |
| `monthlyLimit` | How much of limits.maxExecutionsPerMonth the tenant has used in the current UTC month, whatever range was asked for. Absent for a tenant without that limit. |
| `monthlyLimit.limit` | Runs the tenant may have in a UTC month. |
| `monthlyLimit.reached` | True while the tenant's workflows start no runs by themselves. |
| `monthlyLimit.resetsAt` | When the next month begins. |
| `monthlyLimit.used` | Runs of this month: those that ended in it, and those that began in it and have not ended. Every trigger counts but manual and subworkflow. |
| `to` | Last day of the range, inclusive, as a UTC date. |
| `totals` | The whole range summed. |
| `totals.durationMs` | Wall time of those executions, from queueing to their end, in milliseconds. |
| `totals.executions` | Executions that ended in the range, in any final status. |
| `totals.nodeRuns` | Node runs those executions recorded. |

## List every workspace's API host

`GET /api/v1/endpoint-hosts` (`list-endpoint-hosts`)

Every host a workspace set for its API, by name, with the workspace that has it.

```sh
curl "$KILASFLOW_HOST/api/v1/endpoint-hosts" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "items": [
    {
      "createdAt": "2026-01-02T15:04:05Z",
      "host": "string",
      "provenAt": "2026-01-02T15:04:05Z",
      "tenantId": "string"
    }
  ]
}
```

## Take a host from the workspace that has it

`DELETE /api/v1/endpoint-hosts/{host}` (`remove-endpoint-host`)

The workspace's API stays at its handle. The workspace may set the host again when it can prove it: endpoints.workspace_hosts turns that off for all.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/endpoint-hosts/{host}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `host` | path | string, required | The host, such as api.acme.com. |

**Answers** `204` with no body.
