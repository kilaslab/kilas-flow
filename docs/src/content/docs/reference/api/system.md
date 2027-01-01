---
title: System
description: "Whether the server is up, ready and up to date."
sidebar:
  order: 18
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## Liveness probe

`GET /api/v1/health` (`get-health`)

Reports that the process is up. Does not check dependencies; use /ready for that.

```sh
curl "$KILASFLOW_HOST/api/v1/health"
```

**Answers** `200`:

```json
{
  "answersAgents": true,
  "appSignIn": false,
  "authEnabled": true,
  "status": "ok",
  "version": "0.1.0"
}
```

| Field | Description |
| --- | --- |
| `answersAgents` | Whether AI agents are answered at /mcp, with a key that has scopes. Only on a server that requires a credential, and not with mcp.enabled off. |
| `appSignIn` | Whether an app such as Claude or ChatGPT can sign in to /mcp (mcp.oauth). |
| `authEnabled` | Whether the API requires a credential. When false every call is served without one, and API keys are only enforced once authentication is on, which on a server that runs without it happens when its owner account is created. |
| `status` | Always "ok" when the process is serving traffic. |
| `version` | KilasFlow version. |

## Readiness probe

`GET /api/v1/ready` (`get-ready`)

Reports whether the instance can serve requests.

Verifies that the database is reachable and that no datastore is waiting on a schema migration; the body carries the datastore schema-version spread, counts only. Returns 503 when either check fails: a migration outstanding carries the same datastores block in the problem document, while an unreachable database — a catalogue that cannot be read — carries none.

```sh
curl "$KILASFLOW_HOST/api/v1/ready"
```

**Answers** `200`:

```json
{
  "database": "ok",
  "datastores": {
    "ahead": 0,
    "behind": 0,
    "schemaVersion": 1,
    "spread": {}
  },
  "error": "string",
  "status": "ok"
}
```

Can be missing: `datastores`, `error`.

| Field | Description |
| --- | --- |
| `database` | Database reachability. |
| `datastores` | Datastore schema-version spread; absent when the instance has no datastore store. |
| `datastores.ahead` | Datastores above the served version: a newer build migrated them and this build refuses them. |
| `datastores.behind` | Datastores below the served version: a migration is outstanding. |
| `datastores.schemaVersion` | The datastore schema version this build serves. |
| `datastores.spread` | Datastores per schema version, keyed by the version number. |
| `error` | Why the instance is not ready, when it is not. |
| `status` | Overall readiness. |

**Answers** `503` with a [problem document](/reference/api/errors/). Not ready: the database is unreachable or a datastore migration is outstanding. The body is a problem document; a migration outstanding carries the same `datastores` block the 200 body carries, while an unreachable database carries none.

| Added field | Type | Description |
| --- | --- | --- |
| `datastores` | object | Datastore schema-version spread; the same block the 200 body carries. |
| `datastores.ahead` | integer | Datastores above the served version: a newer build migrated them and this build refuses them. |
| `datastores.behind` | integer | Datastores below the served version: a migration is outstanding. |
| `datastores.schemaVersion` | integer | The datastore schema version this build serves. |
| `datastores.spread` | object | Datastores per schema version, keyed by the version number. |

## Whether there is a newer version, as far as known

`GET /api/v1/updates` (`get-updates`)

What the last look at GitHub found: the newest release, and the published security faults of the version that runs. Contacts nobody. Only for the server's own workspace and the operator.

```sh
curl "$KILASFLOW_HOST/api/v1/updates" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "automatic": false,
  "changelog": "https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md",
  "checkedAt": "2026-01-02T15:04:05Z",
  "faults": [
    {
      "fixedIn": "0.2.1",
      "id": "GHSA-xxxx-xxxx-xxxx",
      "severity": "high",
      "summary": "string",
      "url": "https://flows.example"
    }
  ],
  "newer": false,
  "newest": "v0.2.1",
  "release": false,
  "version": "v0.2.0"
}
```

Can be missing: `checkedAt`, `newest`.

| Field | Description |
| --- | --- |
| `automatic` | Whether the server looks once a day (updates.check). Off, it asks only when somebody calls check-updates. |
| `checkedAt` | When GitHub answered last. Absent if it was not asked since the server started. |
| `faults` | Published security faults of the version that runs. |
| `newer` | Whether newest is newer than version. |
| `newest` | The newest release. |
| `release` | Whether that is a release. Nothing is known about the faults of any other build, and newer is false. |
| `version` | The version that runs. |

## Look for a newer version now

`POST /api/v1/updates/check` (`check-updates`)

Asks api.github.com for the newest release and for published security faults, and answers with what it finds. The question names neither this server nor its version. It installs nothing. Only for the server's own workspace and the operator.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/updates/check" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200` with the same body as [Whether there is a newer version, as far as known](#whether-there-is-a-newer-version-as-far-as-known).
