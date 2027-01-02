---
title: Variables
description: "Values that every workflow of a tenant reads as `$vars.KEY`."
sidebar:
  order: 9
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List variables

`GET /api/v1/variables` (`list-variables`)

Returns every variable of the tenant, ordered by key. Every workflow of the tenant reads them as `$vars.KEY`. The list is not paged: a tenant holds at most 500 variables.

```sh
curl "$KILASFLOW_HOST/api/v1/variables" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

**Answers** `200`:

```json
[
  {
    "createdAt": "2026-01-02T15:04:05Z",
    "id": "string",
    "key": "string",
    "stagingValue": "string",
    "updatedAt": "2026-01-02T15:04:05Z",
    "value": "string"
  }
]
```

Can be missing: `stagingValue`.

| Field | Description |
| --- | --- |
| `key` | The name a workflow reads, as $vars.KEY. |
| `stagingValue` | What a run on staging reads in its place. Absent when staging reads value. |
| `value` | Plain text, stored unencrypted. Never put a secret here: use a credential. |

## Create a variable

`POST /api/v1/variables` (`create-variable`)

Adds a variable. A key the tenant already has answers 409. The next execution that starts reads it.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/variables" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"key":"REGION","value":"jakarta"}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `key` | string, required | Letters, digits and underscores, starting with a letter or underscore, so it reads as $vars.KEY. |
| `stagingValue` | string | What a run on staging reads in its place, such as the address of a test server. Empty has staging read value. An update that leaves it out keeps it. |
| `value` | string, required | Plain text, at most 4096 bytes. Stored unencrypted: a secret belongs in a credential. |

**Answers** `201` with one object of the list that [List variables](#list-variables) answers.

## Update a variable

`PUT /api/v1/variables/{id}` (`update-variable`)

Replaces a variable's key and value, and its staging value when one is given. Renaming onto a key the tenant already has answers 409. Executions already running keep the value they started with.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/variables/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"key":"REGION","value":"bandung"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Variable identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `key` | string, required | Letters, digits and underscores, starting with a letter or underscore, so it reads as $vars.KEY. |
| `stagingValue` | string | What a run on staging reads in its place, such as the address of a test server. Empty has staging read value. An update that leaves it out keeps it. |
| `value` | string, required | Plain text, at most 4096 bytes. Stored unencrypted: a secret belongs in a credential. |

**Answers** `200` with one object of the list that [List variables](#list-variables) answers.

## Delete a variable

`DELETE /api/v1/variables/{id}` (`delete-variable`)

Removes a variable. A workflow that still reads it gets an empty value from the next execution on.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/variables/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Variable identifier. |

**Answers** `204` with no body.
