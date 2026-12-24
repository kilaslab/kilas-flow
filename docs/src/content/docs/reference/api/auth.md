---
title: Authentication and keys
description: "The first account, sign-in, API keys and stream tickets."
sidebar:
  order: 4
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Say whether this server still needs an owner

`GET /api/v1/setup` (`get-setup`)

Public, because it is asked before anybody has an account. It says nothing about who owns the server or whether it has other accounts.

```sh
curl "$KILASFLOW_HOST/api/v1/setup"
```

**Answers** `200`:

```json
{
  "codeRequired": false,
  "container": false,
  "state": "new"
}
```

| Field | Description |
| --- | --- |
| `codeRequired` | Whether creating the owner takes the one-time code from the server's log. Not in the first hour of a new server that only this computer can reach. |
| `container` | Whether the server knows that it runs in a container whose port is published, so its log is the container's. |
| `state` | new: the server has no owner and answers nothing else until it has one. open: it runs without a sign-in, and creating the owner turns sign-in on. done: there is nothing to set up. One of `new`, `open` or `done`. |

## Create the owner account

`POST /api/v1/setup/owner` (`create-owner`)

Creates the account that owns this server, signs it in and turns sign-in on.

It works once: afterwards, and for the second of two requests that arrive together, the answer is 409. Except in the first hour of a new server that only this computer can reach, it takes the one-time code that the server prints in its log.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/setup/owner" \
  -H "content-type: application/json" \
  -d '{"email":"ada@example.com","password":"a long password"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `code` | string | The one-time code from the server's log, where GET /setup says it is required. |
| `email` | string, required | The address to sign in with. On a server that has accounts already it may be one of theirs, with its password. |
| `name` | string | The owner's name, as the dashboard shows it. |
| `password` | string, required | At least 8 characters. Hashed with PBKDF2 before it reaches the database. |

**Answers** `200`:

```json
{
  "email": "user@example.com",
  "expiresAt": "2026-01-02T15:04:05Z",
  "keyId": "string",
  "kind": "string",
  "label": "string",
  "name": "string",
  "scopes": [
    "string"
  ],
  "tenantId": "string",
  "userId": "string",
  "workflowId": "string"
}
```

Can be missing: `email`, `expiresAt`, `keyId`, `label`, `name`, `scopes`, `userId`, `workflowId`.

| Field | Description |
| --- | --- |
| `expiresAt` | Absent when the key does not expire. |
| `keyId` | Set for a machine caller. |
| `kind` | api_key or session. |
| `label` | The key's name, for a machine caller. |
| `scopes` | Absent on a tenant-wide key; present on an agent token. |
| `tenantId` | Tenant every request from this caller is scoped to. |
| `userId` | Set for a signed-in person. |
| `workflowId` | Set when a scoped key is bound to one workflow. |

## Sign in

`POST /api/v1/auth/login` (`login`)

Exchanges an email and password for a session cookie. The cookie is HttpOnly, so the browser can never read it back.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/auth/login" \
  -H "content-type: application/json" \
  -d '{"email":"ada@example.com","password":"a long password"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `email` | string, required | Account email address. |
| `password` | string, required | Account password. |

**Answers** `200` with the same body as [Create the owner account](#create-the-owner-account).

## Sign out

`POST /api/v1/auth/logout` (`logout`)

Clears the session cookie in this browser. The session token itself is stateless and stays valid until it expires, so a copy taken beforehand is not revoked.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/auth/logout"
```

**Answers** `204` with no body.

## Describe the current caller

`GET /api/v1/auth/me` (`get-me`)

Reports the tenant and identity this request authenticated as.

```sh
curl "$KILASFLOW_HOST/api/v1/auth/me" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200` with the same body as [Create the owner account](#create-the-owner-account).

## List API keys

`GET /api/v1/api-keys` (`list-api-keys`)

Lists one page of this tenant's keys, newest first. No secret is ever included. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.

```sh
curl "$KILASFLOW_HOST/api/v1/api-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `limit` | query | integer | Maximum keys to return (default 100). |
| `cursor` | query | string | Opaque cursor from the previous page's X-Next-Cursor header. |

**Answers** `200`:

```json
{
  "items": [
    {
      "createdAt": "2026-01-02T15:04:05Z",
      "expiresAt": "2026-01-02T15:04:05Z",
      "id": "string",
      "label": "string",
      "lastUsedAt": "2026-01-02T15:04:05Z",
      "prefix": "string",
      "revokedAt": "2026-01-02T15:04:05Z",
      "scopes": [
        "string"
      ],
      "workflowId": "string"
    }
  ]
}
```

## Create an API key

`POST /api/v1/api-keys` (`create-api-key`)

Mints a key scoped to the calling tenant and returns it in full exactly once. The server keeps only a hash and cannot show it again.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/api-keys" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"label":"nightly-sync"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `expiresAt` | string | When the key stops working. Omit for no expiry. |
| `label` | string, required | How this key will be recognised later. |
| `scopes` | array of string | workflow:read, workflow:write, workflow:run, workflow:activate, datastore:read, datastore:write. Omit for a tenant-wide key. |
| `workflowId` | string | Narrows a scoped key to one workflow. |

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

## Revoke an API key

`DELETE /api/v1/api-keys/{id}` (`revoke-api-key`)

Stops a key authenticating, immediately and permanently. The row is kept so an audit still has something to name.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/api-keys/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type |
| --- | --- | --- |
| `id` | path | string, required |

**Answers** `200`:

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "expiresAt": "2026-01-02T15:04:05Z",
  "id": "string",
  "label": "string",
  "lastUsedAt": "2026-01-02T15:04:05Z",
  "prefix": "string",
  "revokedAt": "2026-01-02T15:04:05Z",
  "scopes": [
    "string"
  ],
  "workflowId": "string"
}
```

Can be missing: `expiresAt`, `lastUsedAt`, `revokedAt`, `scopes`, `workflowId`.

| Field | Description |
| --- | --- |
| `lastUsedAt` | Accurate to about a minute. |
| `prefix` | Public handle, enough to recognise a key in a log. |
| `scopes` | Absent on a tenant-wide key; present on an agent token. |
| `workflowId` | Set when a scoped key is bound to one workflow. |

## Describe an app that asks to sign in

`GET /api/v1/oauth/request` (`get-app-request`)

What the page shows that asks a person whether an app may use `/mcp` in their workspace. Only a browser signed in to the dashboard gets it.

```sh
curl "$KILASFLOW_HOST/api/v1/oauth/request?request={request}" \
  -b "__Host-kilasflow_session=$SESSION"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `request` | query | string, required | The request, from the address of the page. |

**Answers** `200`:

```json
{
  "email": "user@example.com",
  "expiresAt": "2026-01-02T15:04:05Z",
  "host": "string",
  "name": "string",
  "onThisComputer": false,
  "scopes": [
    "string"
  ],
  "viewer": "string",
  "workspace": "string"
}
```

| Field | Description |
| --- | --- |
| `email` | The account that would let it in. |
| `expiresAt` | When the request runs out. |
| `host` | Where the answer goes. This is what tells one app from another that uses its name. |
| `name` | What the app calls itself. Nobody has checked it. |
| `onThisComputer` | Whether that is a program on the computer the browser runs on. |
| `scopes` | What the app asked for. |
| `viewer` | Stands for the account and the workspace shown here. Send it back with the answer. |
| `workspace` | The workspace it would get into. |

## Answer an app that asks to sign in

`POST /api/v1/oauth/request` (`answer-app-request`)

Lets the app in or turns it away, once. It takes the browser of a signed-in person, on a page of this server: a key can't, nor another site. It answers 409 when another account is signed in by now than the one that was shown the request.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/oauth/request" \
  -b "__Host-kilasflow_session=$SESSION" \
  -H "content-type: application/json" \
  -d '{"allow":false,"request":"string","viewer":"string"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `allow` | boolean, required | Whether to let the app in. |
| `request` | string, required | The request, from the address of the page. |
| `scopes` | array of string | What the app may do. Reading is always part of it. One of `workflow:read`, `workflow:write`, `workflow:run` or `workflow:activate`. |
| `viewer` | string, required | The viewer of the request that was shown. |

**Answers** `200`:

```json
{
  "redirectTo": "string"
}
```

| Field | Description |
| --- | --- |
| `redirectTo` | The app's own address, with the answer in it. Good for one minute and one use. |

## List connected apps

`GET /api/v1/oauth/grants` (`list-connected-apps`)

Lists the apps that were let in to `/mcp` and whose access has not ended, newest first. While `mcp.oauth` is off they can't use it, and are listed so that they can be disconnected.

```sh
curl "$KILASFLOW_HOST/api/v1/oauth/grants" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "items": [
    {
      "createdAt": "2026-01-02T15:04:05Z",
      "email": "user@example.com",
      "host": "string",
      "id": "string",
      "lastUsedAt": "2026-01-02T15:04:05Z",
      "name": "string",
      "scopes": [
        "string"
      ]
    }
  ]
}
```

## Disconnect an app

`DELETE /api/v1/oauth/grants/{id}` (`disconnect-app`)

Ends the app's access at once, also for a call that is under way. The workflows it made stay.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/oauth/grants/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type |
| --- | --- | --- |
| `id` | path | string, required |

**Answers** `204` with no body.

## Mint an execution stream ticket

`POST /api/v1/stream-tickets` (`create-stream-ticket`)

EventSource cannot send an Authorization header, so a caller exchanges its credential for a single-use ticket and spends it on the events endpoint. Tickets live for seconds and name one execution.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/stream-tickets" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"executionId":"EXECUTION_ID"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `executionId` | string, required | Execution whose events will be streamed. |

**Answers** `201`:

```json
{
  "executionId": "string",
  "expiresAt": "2026-01-02T15:04:05Z",
  "ticket": "string"
}
```

| Field | Description |
| --- | --- |
| `ticket` | Spend as the ticket query parameter on the events endpoint. |
