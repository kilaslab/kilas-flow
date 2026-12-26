---
title: Errors
description: "What an error answer looks like, and the codes your code can act on."
sidebar:
  order: 10
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

Every error answers with a problem document (RFC 9457) of the type `application/problem+json`. Go by its status and by the codes below. The text in `detail` can change.

| Field | Type | Description |
| --- | --- | --- |
| `detail` | string | A human-readable explanation specific to this occurrence of the problem. |
| `errors` | array of object | Optional list of individual error details. |
| `instance` | string | A URI reference that identifies the specific occurrence of the problem. |
| `status` | integer | HTTP status code. |
| `title` | string | A short, human-readable summary of the problem type. This value should not change between occurrences of the error. |
| `type` | string | A URI reference to human-readable documentation for the error. |

Each entry of `errors` has:

| Field | Type | Description |
| --- | --- | --- |
| `location` | string | Where the error occurred, e.g. 'body.items[3].tags' or 'path.thing-id'. |
| `message` | string | Error message text. |
| `value` | any | The value at the given location. |

A `503` of `GET /api/v1/ready` can have [one more field](/reference/api/system/).

## Workflow validation issues

A workflow that cannot run answers `422`. The `value` of each error then has `code`, `nodeId` and `connectionId`, so your app can point at the node. New codes can appear. Show one you do not know by its message, at `nodeId` when there is one.

## Codes

These errors have a code in `value.code`.

| Code | Status | Meaning | What to do |
| --- | --- | --- | --- |
| `idempotency_key_reused` | `409` | The `Idempotency-Key` was used for a different request. | Send a new key. |
| `idempotency_key_in_flight` | `409` | The first request with this key is still running. | Wait for `Retry-After`, and send the same key again. |
| `active_workflow_limit_reached` | `409` | The tenant has `limits.maxActiveWorkflows` active workflows. `value.limit` and `value.active` have the numbers. | Deactivate a workflow, or ask the operator to raise the [limit](/operate/tenants/#tenant-settings). |
| `monthly_execution_limit_reached` | `429` | The tenant has used the runs of `limits.maxExecutionsPerMonth`. `value.limit` and `value.used` have the numbers. A webhook, form, chat or endpoint has only `code` and `resetsAt`, beside `detail` and not in `value`. | Wait until `resetsAt`, or ask the operator to raise the [limit](/operate/tenants/#runs-per-month). There is no `Retry-After`. |

[Idempotent requests](/guides/idempotency/) explains the first two. Publishing a version of an active workflow is never refused for the third.

`limits.maxConcurrentExecutions` refuses nothing. A run past it stays `queued` until another run of the tenant ends.
