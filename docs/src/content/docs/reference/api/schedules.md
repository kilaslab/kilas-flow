---
title: Schedules
description: "Cron-style triggers owned by a workflow. Generated from the live OpenAPI document."
sidebar:
  order: 5
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Cron-style triggers owned by a workflow.

Which time zone a cron is read in depends on how the schedule came to exist. A cron you send to these operations is read in UTC unless the expression starts with a `TZ=Area/City ` prefix, for example `TZ=Asia/Jakarta 0 9 * * *` (`CRON_TZ=` also works), and the expression may carry a leading seconds field. The resource does not report a zone. A schedule that activating a workflow registers from its Schedule Trigger node is different: it is read in the workflow’s `timezone` setting, falling back to the instance’s `execution.default_timezone`, and to UTC only when neither is set. Imported n8n workflows keep their zone this way.

## List schedules (`list-schedules`)

`GET /api/v1/schedules`

Returns one page of cron schedules, oldest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | no | integer | Maximum schedules to return (default 100) |
| `cursor` | query | no | string | Opaque cursor from the previous page's X-Next-Cursor header |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `array or null` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/schedules" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage schedules.”

## Create a schedule (`create-schedule`)

`POST /api/v1/schedules`

Binds a cron expression to a workflow.

Request body: `application/json` — `ScheduleBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | Whether this schedule fires |
| `cron` | yes | `string` | Cron expression: five fields, or six with a leading seconds field. Read in UTC unless it starts with a TZ=Area/City prefix and a space, for example TZ=Asia/Jakarta 0 9 * * * |
| `nodeId` | no | `string` | Schedule trigger node in that workflow |
| `workflowId` | no | `string` | Workflow to run; immutable after creation |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `ScheduleResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ScheduleResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `createdAt` | yes | `string` | — |
| `cron` | yes | `string` | — |
| `id` | yes | `string` | — |
| `lastRunAt` | no | `string` | — |
| `nextRunAt` | no | `string` | — |
| `nodeId` | no | `string` | — |
| `updatedAt` | yes | `string` | — |
| `workflowId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "active": false,
  "cron": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "createdAt": "2026-01-02T15:04:05Z",
  "cron": "string",
  "id": "string",
  "lastRunAt": "2026-01-02T15:04:05Z",
  "nextRunAt": "2026-01-02T15:04:05Z",
  "nodeId": "string",
  "updatedAt": "2026-01-02T15:04:05Z",
  "workflowId": "string"
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/schedules" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"active":false,"cron":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage schedules.”

## Update a schedule (`update-schedule`)

`PUT /api/v1/schedules/{id}`

Replaces the cron expression and activation state.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Schedule identifier |

Request body: `application/json` — `ScheduleBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | Whether this schedule fires |
| `cron` | yes | `string` | Cron expression: five fields, or six with a leading seconds field. Read in UTC unless it starts with a TZ=Area/City prefix and a space, for example TZ=Asia/Jakarta 0 9 * * * |
| `nodeId` | no | `string` | Schedule trigger node in that workflow |
| `workflowId` | no | `string` | Workflow to run; immutable after creation |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ScheduleResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ScheduleResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `active` | yes | `boolean` | — |
| `createdAt` | yes | `string` | — |
| `cron` | yes | `string` | — |
| `id` | yes | `string` | — |
| `lastRunAt` | no | `string` | — |
| `nextRunAt` | no | `string` | — |
| `nodeId` | no | `string` | — |
| `updatedAt` | yes | `string` | — |
| `workflowId` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "active": false,
  "cron": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "active": false,
  "createdAt": "2026-01-02T15:04:05Z",
  "cron": "string",
  "id": "string",
  "lastRunAt": "2026-01-02T15:04:05Z",
  "nextRunAt": "2026-01-02T15:04:05Z",
  "nodeId": "string",
  "updatedAt": "2026-01-02T15:04:05Z",
  "workflowId": "string"
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/schedules/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"active":false,"cron":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage schedules.”

## Delete a schedule (`delete-schedule`)

`DELETE /api/v1/schedules/{id}`

Removes a cron schedule.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Schedule identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/schedules/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage schedules.”

## Preview a cron expression (`preview-schedule`)

`GET /api/v1/schedules/preview`

Reads a cron expression the way the scheduler will, without storing anything: the zone it is read in, the expression in plain words, and the next times it would fire. The times come from the same calculation that advances a stored schedule. An expression create-schedule would refuse is refused here with the same 422, located on `cron`.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `cron` | query | yes | string | Cron expression to read, as create-schedule takes it: five fields, or six with a leading seconds field, optionally after a TZ=Area/City prefix |
| `locale` | query | no | string | Language of the description |
| `count` | query | no | integer | How many upcoming fire times to return |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `SchedulePreviewResource` |
| `default` | Error | `application/problem+json` |

Fields of the `SchedulePreviewResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `cron` | yes | `string` | The expression that was read, trimmed |
| `description` | yes | `string` | The expression in plain words, in the requested locale. It names no zone: timezone does. |
| `nextRuns` | yes | `array or null` | The next times the schedule would fire, soonest first, as instants in UTC |
| `timezone` | yes | `string` | The IANA zone the expression is read in: the one its TZ= prefix names, or UTC |

Response (skeleton — every field, placeholder values):

```json
{
  "cron": "string",
  "description": "string",
  "nextRuns": [
    "2026-01-02T15:04:05Z"
  ],
  "timezone": "string"
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/schedules/preview" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage schedules.”

## List schedule timezones (`list-schedule-timezones`)

`GET /api/v1/schedules/timezones`

Returns the IANA zones this server can read a schedule in, from the zone database of the host it runs on. A host without one answers UTC alone.

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ScheduleTimezonesResource` |
| `default` | Error | `application/problem+json` |

Fields of the `ScheduleTimezonesResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `timezones` | yes | `array or null` | IANA zone names this server can load, UTC first and the rest in alphabetical order. Any of them may follow TZ= in a cron expression. |

Response (skeleton — every field, placeholder values):

```json
{
  "timezones": [
    "string"
  ]
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/schedules/timezones" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage schedules.”
