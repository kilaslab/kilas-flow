---
title: Schedules
description: "Schedules that start a workflow."
sidebar:
  order: 5
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

A cron you send here is read in UTC. To use another zone, start it with `TZ=Area/City`, for example `TZ=Asia/Jakarta 0 9 * * *`. `CRON_TZ=` works too, and the cron may have a field for seconds in front.

A **Schedule** node is different. Its cron is read in the workflow’s `timezone` setting, then in the server’s `execution.default_timezone`, and in UTC when neither is set. The `cron` you get back starts with `TZ=` and that zone, unless it is UTC.

## List schedules

`GET /api/v1/schedules` (`list-schedules`)

Returns one page of cron schedules, oldest first. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.

```sh
curl "$KILASFLOW_HOST/api/v1/schedules" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `limit` | query | integer | Maximum schedules to return (default 100). |
| `cursor` | query | string | Opaque cursor from the previous page's X-Next-Cursor header. |
| `locale` | query | string | Language of each description. One of `en` or `id`. |

**Answers** `200`:

```json
[
  {
    "active": false,
    "createdAt": "2026-01-02T15:04:05Z",
    "cron": "string",
    "description": "string",
    "everyDays": 0,
    "everyHours": 0,
    "everyMinutes": 0,
    "everyMonths": 0,
    "everyWeeks": 0,
    "id": "string",
    "lastRunAt": "2026-01-02T15:04:05Z",
    "nextRunAt": "2026-01-02T15:04:05Z",
    "nodeId": "string",
    "updatedAt": "2026-01-02T15:04:05Z",
    "workflowId": "string"
  }
]
```

Can be missing: `description`, `everyDays`, `everyHours`, `everyMinutes`, `everyMonths`, `everyWeeks`, `lastRunAt`, `nextRunAt`, `nodeId`.

| Field | Description |
| --- | --- |
| `description` | When it runs, in plain words, with what it counts (every 2 days). It names no zone. |
| `everyDays` | The same in days, for a trigger set to every 2 days or more. The expression by itself begins again on the first of each month. |
| `everyHours` | The same in hours, for a number of hours that doesn't go evenly into a day, such as 5. |
| `everyMinutes` | The same in minutes, for a number of minutes that doesn't go evenly into an hour, such as 45. |
| `everyMonths` | The same in months, for a number of months that doesn't go evenly into a year, such as 5. |
| `everyWeeks` | How many weeks lie between the weeks this schedule runs in, for a Schedule trigger set to every 2 weeks or more. Absent when it runs every week the expression matches. |

## Create a schedule

`POST /api/v1/schedules` (`create-schedule`)

Binds a cron expression to a workflow.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/schedules" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "workflowId": "WORKFLOW_ID",
  "cron": "TZ=Asia/Jakarta 0 9 * * *",
  "active": true
}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `active` | boolean, required | Whether this schedule fires. |
| `cron` | string, required | Cron expression: five fields, or six with a leading seconds field. Read in UTC unless it starts with a TZ=Area/City prefix and a space, for example TZ=Asia/Jakarta 0 9 \* \* \*. |
| `nodeId` | string | Schedule trigger node in that workflow. |
| `workflowId` | string | Workflow to run; immutable after creation. |

**Answers** `201` with one object of the list that [List schedules](#list-schedules) answers.

## Update a schedule

`PUT /api/v1/schedules/{id}` (`update-schedule`)

Replaces the cron expression and activation state.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/schedules/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"cron":"TZ=Asia/Jakarta 0 9 * * *","active":false}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Schedule identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `active` | boolean, required | Whether this schedule fires. |
| `cron` | string, required | Cron expression: five fields, or six with a leading seconds field. Read in UTC unless it starts with a TZ=Area/City prefix and a space, for example TZ=Asia/Jakarta 0 9 \* \* \*. |
| `nodeId` | string | Schedule trigger node in that workflow. |
| `workflowId` | string | Workflow to run; immutable after creation. |

**Answers** `200` with one object of the list that [List schedules](#list-schedules) answers.

## Delete a schedule

`DELETE /api/v1/schedules/{id}` (`delete-schedule`)

Removes a cron schedule.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/schedules/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Schedule identifier. |

**Answers** `204` with no body.

## Preview a cron expression

`GET /api/v1/schedules/preview` (`preview-schedule`)

Reads a cron expression the way the scheduler will, without storing anything: the zone it is read in, the expression in plain words, and the next times it would fire.

The times come from the same calculation that advances a stored schedule. An expression create-schedule would refuse is refused here with the same 422, located on `cron`.

```sh
curl "$KILASFLOW_HOST/api/v1/schedules/preview?cron={cron}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `cron` | query | string, required | Cron expression to read, as create-schedule takes it: five fields, or six with a leading seconds field, optionally after a TZ=Area/City prefix. |
| `locale` | query | string | Language of the description. One of `en` or `id`. |
| `count` | query | integer | How many upcoming fire times to return. |

**Answers** `200`:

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

| Field | Description |
| --- | --- |
| `cron` | The expression that was read, trimmed. |
| `description` | The expression in plain words, in the requested locale. It names no zone: timezone does. |
| `nextRuns` | The next times the schedule would fire, soonest first, as instants in UTC. |
| `timezone` | The IANA zone the expression is read in: the one its TZ= prefix names, or UTC. |

## List schedule timezones

`GET /api/v1/schedules/timezones` (`list-schedule-timezones`)

Returns the IANA zones this server can read a schedule in, from the zone database of the host it runs on. A host without one answers UTC alone.

```sh
curl "$KILASFLOW_HOST/api/v1/schedules/timezones" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
{
  "timezones": [
    "string"
  ]
}
```

| Field | Description |
| --- | --- |
| `timezones` | IANA zone names this server can load, UTC first and the rest in alphabetical order. Any of them may follow TZ= in a cron expression. |
