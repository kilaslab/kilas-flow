---
title: Datastores
description: "Tenant-owned row stores: tables, columns, rows, files in file columns, CSV export, and CSV, JSON or NDJSON import, in the request or as a job. Generated from the live OpenAPI document."
sidebar:
  order: 14
---

<!-- Generated from the live OpenAPI document by scripts/generate-api-reference.mjs — do not edit by hand. -->

> **Generated reference — KilasFlow `0.1.0-dev`.** Produced from the OpenAPI document a real binary serves at `/api/openapi.json`, not hand-written. [Which reference to trust](/reference/api/).

Tenant-owned row stores: tables, columns, rows, files in file columns, CSV export, and CSV, JSON or NDJSON import, in the request or as a job.

## List datastores (`list-datastores`)

`GET /api/v1/datastores`

Returns one page of data tables, in name order. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | no | integer | Maximum datastores to return (default 100) |
| `cursor` | query | no | string | Opaque cursor from the previous page's X-Next-Cursor header |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreListOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreListOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `items` | yes | `array or null` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "items": [
    {
      "columns": [
        {
          "accept": [
            "string"
          ],
          "default": null,
          "name": "string",
          "options": [
            "string"
          ],
          "references": "string",
          "required": false,
          "type": "string",
          "unique": false
        }
      ],
      "id": "string",
      "name": "string"
    }
  ]
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Listing names every table in the tenant, and creating one is schema work. A datastore session is confined to the one table it was minted for.

## Create a datastore (`create-datastore`)

`POST /api/v1/datastores`

Creates a data table; columns are added afterwards.

Request body: `application/json` — `CreateDatastoreInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `columns` | no | `array or null` | User columns; empty means system columns only |
| `name` | yes | `string` | Display name |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `DatastoreResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `columns` | yes | `array or null` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "columns": [
    {
      "accept": [
        "string"
      ],
      "default": null,
      "name": "string",
      "options": [
        "string"
      ],
      "references": "string",
      "required": false,
      "type": "string",
      "unique": false
    }
  ],
  "id": "string",
  "name": "string"
}
```

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/datastores" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"string"}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const datastore = await client.createDatastore({
  name: "orders",
  columns: [{ name: "email", type: "string" }],
});
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"name": "orders", "columns": []map[string]string{{"name": "email", "type": "string"}}})
resp, err := http.Post(baseURL+"/api/v1/datastores", "application/json", bytes.NewReader(payload))
```

:::

Embed: Deny — `403` “This embed session cannot manage datastores.” Listing names every table in the tenant, and creating one is schema work. A datastore session is confined to the one table it was minted for.

## Get a datastore (`get-datastore`)

`GET /api/v1/datastores/{id}`

Returns one data table with its columns.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `columns` | yes | `array or null` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "columns": [
    {
      "accept": [
        "string"
      ],
      "default": null,
      "name": "string",
      "options": [
        "string"
      ],
      "references": "string",
      "required": false,
      "type": "string",
      "unique": false
    }
  ],
  "id": "string",
  "name": "string"
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Draft a REST API for a datastore (`get-datastore-endpoint-workflow`)

`GET /api/v1/datastores/{id}/endpoint-workflow`

Returns a workflow draft that serves the data table as a REST resource: list (keyset pages), get, create, update and delete, each an API Endpoint with a request schema built from the table's columns. Nothing is saved; create the draft with POST /workflows and activate it.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `resource` | query | no | string | Path segment the API is served under, such as products: 1 to 40 lower-case letters, digits or hyphens, starting with a letter. Empty derives it from the table's name |
| `version` | query | no | string | Endpoint version, v1 when empty |
| `authentication` | query | no | string | apiKey (the default) answers callers holding one of the workspace's endpoint keys; none answers anyone. Other modes need a credential and are chosen in the editor |
| `operations` | query | no | string | Comma-separated subset of list, get, create, update and delete. Empty means all five |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreEndpointWorkflowOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreEndpointWorkflowOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | `WorkflowDocumentInput` | A workflow draft that serves the table as a REST resource. Nothing is saved: create it with POST /workflows, then activate it |
| `document.baseVersionId` | no | `string` | Latest version ID the editor saved from; a save from a stale revision is refused with 409 |
| `document.connections` | yes | `array or null` | — |
| `document.name` | yes | `string` | — |
| `document.nodes` | yes | `array or null` | — |
| `document.pinData` | no | `object` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them |
| `document.schemaVersion` | yes | `integer` | — |
| `document.settings` | yes | `object` | — |
| `document.tags` | no | `array or null` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag= |

Response (skeleton — every field, placeholder values):

```json
{
  "document": {
    "baseVersionId": "string",
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {},
        "target": {}
      }
    ],
    "name": "string",
    "nodes": [
      {
        "credentials": {},
        "disabled": false,
        "id": "string",
        "name": "string",
        "parameters": {},
        "position": {},
        "settings": {},
        "type": "string",
        "typeVersion": 1
      }
    ],
    "pinData": {},
    "schemaVersion": 0,
    "settings": {},
    "tags": [
      "string"
    ]
  }
}
```

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/endpoint-workflow" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Rename a datastore (`rename-datastore`)

`PUT /api/v1/datastores/{id}`

Renames a data table; columns change through the column endpoints.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Request body: `application/json` — `RenameDatastoreInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `name` | yes | `string` | New display name |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `columns` | yes | `array or null` | — |
| `id` | yes | `string` | — |
| `name` | yes | `string` | — |

Request (minimal — required fields only):

```json
{
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "columns": [
    {
      "accept": [
        "string"
      ],
      "default": null,
      "name": "string",
      "options": [
        "string"
      ],
      "references": "string",
      "required": false,
      "type": "string",
      "unique": false
    }
  ],
  "id": "string",
  "name": "string"
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Delete a datastore (`delete-datastore`)

`DELETE /api/v1/datastores/{id}`

Removes a data table and every row it holds.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Add a column (`add-datastore-column`)

`POST /api/v1/datastores/{id}/columns`

Appends one user column to a data table.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Request body: `application/json` — `DatastoreColumnInput` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `accept` | no | `array or null` | Media types a file column accepts, each type/subtype (application/pdf) or type/* (image/*); a range never admits HTML, SVG, XML or script, which must be named. Empty accepts any type. Only for file columns |
| `default` | no |  | Value an inserted row takes when it gives none; it must fit the column type. Not for reference columns |
| `name` | yes | `string` | Column name |
| `options` | no | `array or null` | Allowed values of an options column, 1 to 100, each at most 255 bytes. Only for options columns |
| `references` | no | `string` | Id of the data table in the same workspace a reference column points into; the column holds that table's row ids. Only for reference columns |
| `required` | no | `boolean` | Every row must hold a value. Adding a required column to a table that has rows needs a default |
| `type` | yes | `string` | Column type: string, number, integer, decimal, boolean, date (an instant; datetime is an alias), dateOnly (a calendar day, YYYY-MM-DD), options, json, reference or file (one uploaded file per row; needs binary storage) |
| `unique` | no | `boolean` | Refuse a second row with the same non-empty value. Not for boolean or json columns |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreColumnResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreColumnResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `accept` | no | `array or null` | Media types a file column accepts (type/subtype or type/*); empty accepts any |
| `default` | no |  | Value an inserted row takes when it gives none |
| `name` | yes | `string` | — |
| `options` | no | `array or null` | Allowed values of an options column, in display order |
| `references` | no | `string` | Id of the data table a reference column points into |
| `required` | no | `boolean` | Every row must hold a value: an insert needs one (or the default) and no write may set it to null |
| `type` | yes | `string` | — |
| `unique` | no | `boolean` | No two rows may hold the same non-empty value |

Request (minimal — required fields only):

```json
{
  "name": "string",
  "type": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "accept": [
    "string"
  ],
  "default": null,
  "name": "string",
  "options": [
    "string"
  ],
  "references": "string",
  "required": false,
  "type": "string",
  "unique": false
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/columns" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"string","type":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Rename a column (`rename-datastore-column`)

`PUT /api/v1/datastores/{id}/columns/{name}`

Renames one user column of a data table.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `name` | path | yes | string | Column name |

Request body: `application/json` — `RenameDatastoreColumnInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `name` | yes | `string` | New column name |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreColumnResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreColumnResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `accept` | no | `array or null` | Media types a file column accepts (type/subtype or type/*); empty accepts any |
| `default` | no |  | Value an inserted row takes when it gives none |
| `name` | yes | `string` | — |
| `options` | no | `array or null` | Allowed values of an options column, in display order |
| `references` | no | `string` | Id of the data table a reference column points into |
| `required` | no | `boolean` | Every row must hold a value: an insert needs one (or the default) and no write may set it to null |
| `type` | yes | `string` | — |
| `unique` | no | `boolean` | No two rows may hold the same non-empty value |

Request (minimal — required fields only):

```json
{
  "name": "string"
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "accept": [
    "string"
  ],
  "default": null,
  "name": "string",
  "options": [
    "string"
  ],
  "references": "string",
  "required": false,
  "type": "string",
  "unique": false
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"string"}'
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Make a column unique (`set-datastore-column-unique`)

`PUT /api/v1/datastores/{id}/columns/{name}/unique`

Makes one user column refuse repeated values, or allow them again. Making a column unique over rows that already repeat a value answers 409 and changes nothing.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `name` | path | yes | string | Column name |

Request body: `application/json` — `SetDatastoreColumnUniqueInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `unique` | yes | `boolean` | true to refuse repeated values, false to allow them again |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreColumnResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreColumnResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `accept` | no | `array or null` | Media types a file column accepts (type/subtype or type/*); empty accepts any |
| `default` | no |  | Value an inserted row takes when it gives none |
| `name` | yes | `string` | — |
| `options` | no | `array or null` | Allowed values of an options column, in display order |
| `references` | no | `string` | Id of the data table a reference column points into |
| `required` | no | `boolean` | Every row must hold a value: an insert needs one (or the default) and no write may set it to null |
| `type` | yes | `string` | — |
| `unique` | no | `boolean` | No two rows may hold the same non-empty value |

Request (minimal — required fields only):

```json
{
  "unique": false
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "accept": [
    "string"
  ],
  "default": null,
  "name": "string",
  "options": [
    "string"
  ],
  "references": "string",
  "required": false,
  "type": "string",
  "unique": false
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}/unique" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"unique":false}'
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Delete a column (`delete-datastore-column`)

`DELETE /api/v1/datastores/{id}/columns/{name}`

Removes one user column from a data table.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `name` | path | yes | string | Column name |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `204` | No Content |  |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Insert a row (`insert-datastore-row`)

`POST /api/v1/datastores/{id}/rows`

Writes one row and reads it back. Send Idempotency-Key to make a retry safe: 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `Idempotency-Key` | header | no | string | 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency. |

Request body: `application/json` — `InsertRowInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `values` | yes | `object` | User column values keyed by column name |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `201` | Created | `application/json` — `object` |
| `default` | Error | `application/problem+json` |

Request (minimal — required fields only):

```json
{
  "values": {}
}
```

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"values":{}}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const row = await client.insertDatastoreRow(datastoreId, { email: "user@example.com" },
  { idempotencyKey: crypto.randomUUID() });
```

```go title="Go"
payload, _ := json.Marshal(map[string]string{"email": "user@example.com"})
req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/datastores/"+url.PathEscape(datastoreId)+"/rows", bytes.NewReader(payload))
req.Header.Set("Idempotency-Key", idempotencyKey)
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Get a row (`get-datastore-row`)

`GET /api/v1/datastores/{id}/rows/{rowId}`

Returns one row by id.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `rowId` | path | yes | integer | Row identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `object` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## List rows (`list-datastore-rows`)

`GET /api/v1/datastores/{id}/rows`

Returns one page of rows with the cursor for the next, in id order or in the order the sort keys give with id as the final tiebreaker. Paging is keyset, so rows written while a client pages never shift onto a page already read.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `limit` | query | no | integer | Page size; clamped to the store maximum |
| `cursor` | query | no | string | Opaque cursor from a previous page |
| `match` | query | no | string | Any condition matches any, All conditions matches all; default Any condition |
| `columnName` | query | no | array or null | Filter column, repeated; zipped with condition and value by position |
| `condition` | query | no | array or null | Filter operator, repeated |
| `value` | query | no | array or null | Filter value as JSON, repeated; unquoted text stays a string |
| `filter` | query | no | string | A whole filter as JSON, {type, filters, groups}, for nested AND/OR groups (at most 4 levels deep and 100 conditions); use it instead of the repeated triples, not beside them |
| `sort` | query | no | array or null | Sort key as column or column:asc or column:desc, repeated or comma-separated, at most 5; id ascending breaks ties. NULL sorts first ascending and last descending. A cursor is valid only with the sort that issued it |
| `select` | query | no | array or null | Columns to return, repeated or comma-separated, at most 100; id, createdAt and updatedAt are always returned. Absent returns every column |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `RowListOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `RowListOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `items` | yes | `array or null` | — |
| `nextCursor` | no | `string` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "items": [
    {}
  ],
  "nextCursor": "string"
}
```

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
for await (const row of client.iterateDatastoreRows(datastoreId)) {
  console.log(row);
}
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/datastores/" + url.PathEscape(datastoreId) + "/rows?limit=100")
```

:::

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Count rows (`count-datastore-rows`)

`GET /api/v1/datastores/{id}/rows/count`

Returns how many rows match the filter, with the same filter parameters list-datastore-rows takes; without a filter it counts the whole table. A count and a listing taken at different moments can differ when rows are written in between.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `match` | query | no | string | Any condition matches any, All conditions matches all; default Any condition |
| `columnName` | query | no | array or null | Filter column, repeated; zipped with condition and value by position |
| `condition` | query | no | array or null | Filter operator, repeated |
| `value` | query | no | array or null | Filter value as JSON, repeated; unquoted text stays a string |
| `filter` | query | no | string | A whole filter as JSON, {type, filters, groups}, for nested AND/OR groups (at most 4 levels deep and 100 conditions); use it instead of the repeated triples, not beside them |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `RowCountOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `RowCountOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `count` | yes | `integer` | Rows matching the filter; every row when there is none |

Response (skeleton — every field, placeholder values):

```json
{
  "count": 0
}
```

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/count" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const { count } = await client.countDatastoreRows(datastoreId,
  { match: "and", columnName: ["plan"], condition: ["eq"], value: ["pro"] });
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/datastores/" + url.PathEscape(datastoreId) + "/rows/count?match=and&columnName=plan&condition=eq&value=pro")
```

:::

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Update rows (`update-datastore-rows`)

`PUT /api/v1/datastores/{id}/rows`

Sets columns on every row matching the filter. One statement, atomic per row on both drivers: concurrent writers never interleave inside a row and the last writer wins; no row lock is taken. Pass ifUpdatedAt — a row's updatedAt exactly as a previous read returned it — to make the write conditional: the filter must then match exactly one row and the write lands only if the row is unchanged. A stale stamp answers 409 with the row's current updatedAt in errors[0].value, so the caller retries against the new stamp without a second read.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Request body: `application/json` — `UpdateRowsInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `filter` | yes | `Filter` | Rows to update; an empty filter is refused |
| `filter.filters` | yes | `array or null` | — |
| `filter.groups` | no | `array or null` | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all |
| `filter.type` | yes | `string` | — |
| `ifUpdatedAt` | no | `string` | A row's updatedAt exactly as a previous read returned it; when present the filter must match exactly one row and the write lands only if that row is unchanged |
| `values` | yes | `object` | Columns to set |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `UpdateRowsOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `UpdateRowsOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `matched` | yes | `integer` | — |
| `rows` | yes | `array or null` | — |

Request (minimal — required fields only):

```json
{
  "filter": {
    "filters": [
      {
        "columnName": "string",
        "condition": "string",
        "value": null
      }
    ],
    "groups": [
      {
        "filters": [
          {}
        ],
        "groups": [
          {}
        ],
        "type": "string"
      }
    ],
    "type": "string"
  },
  "values": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "matched": 0,
  "rows": [
    {}
  ]
}
```

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"filter":{"filters":[{"columnName":"string","condition":"string","value":null}],"groups":[{"filters":[{}],"groups":[{}],"type":"string"}],"type":"string"},"values":{}}'
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Upsert rows (`upsert-datastore-row`)

`POST /api/v1/datastores/{id}/rows/upsert`

Updates every row matching the filter, or inserts one row when nothing matches. When the filter is exactly one condition, id equals a value between 1 and 9007199254740991, this is a single INSERT ... ON CONFLICT statement on both drivers: it never inserts the same id twice and a missing id is created at exactly that id. The same holds for exactly one eq condition with a non-empty value on a unique column: one statement that inserts the key once and updates it after. Matched on any other column it is read-then-write in no single transaction, so two concurrent upserts against the same filter may both insert. A counter or flag that must not lose writes uses increment. Send Idempotency-Key to make a retry safe: 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `Idempotency-Key` | header | no | string | 1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means no idempotency. |

Request body: `application/json` — `UpsertRowInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `filter` | yes | `Filter` | Rows to match; on no match one row is inserted |
| `filter.filters` | yes | `array or null` | — |
| `filter.groups` | no | `array or null` | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all |
| `filter.type` | yes | `string` | — |
| `values` | yes | `object` | Columns to set or to insert with |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `UpsertRowOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `UpsertRowOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `inserted` | yes | `boolean` | — |
| `matched` | yes | `integer` | — |
| `rows` | yes | `array or null` | — |

Request (minimal — required fields only):

```json
{
  "filter": {
    "filters": [
      {
        "columnName": "string",
        "condition": "string",
        "value": null
      }
    ],
    "groups": [
      {
        "filters": [
          {}
        ],
        "groups": [
          {}
        ],
        "type": "string"
      }
    ],
    "type": "string"
  },
  "values": {}
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "inserted": false,
  "matched": 0,
  "rows": [
    {}
  ]
}
```

:::code

```sh title="curl"
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/upsert" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"filter":{"filters":[{"columnName":"string","condition":"string","value":null}],"groups":[{"filters":[{}],"groups":[{}],"type":"string"}],"type":"string"},"values":{}}'
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const result = await client.upsertDatastoreRow(datastoreId,
  datastoreFilter("and", [{ column: "email", operator: "eq", value: "user@example.com" }]),
  { email: "user@example.com", plan: "pro" },
  { idempotencyKey: crypto.randomUUID() });
```

```go title="Go"
payload, _ := json.Marshal(map[string]any{"filter": map[string]any{"type": "and", "filters": []any{map[string]any{"column": "email", "operator": "eq", "value": "user@example.com"}}}, "values": map[string]string{"email": "user@example.com", "plan": "pro"}})
req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/datastores/"+url.PathEscape(datastoreId)+"/rows/upsert", bytes.NewReader(payload))
req.Header.Set("Idempotency-Key", idempotencyKey)
resp, err := http.DefaultClient.Do(req)
```

:::

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Increment rows (`increment-datastore-rows`)

`POST /api/v1/datastores/{id}/rows/increment`

Adds amount (default 1, may be negative) to a number column on every matching row in one statement, atomic per row on both drivers, and returns each row as that statement left it. A NULL cell counts as zero. Concurrent increments never lose a write.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Request body: `application/json` — `IncrementRowsInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `amount` | no | `number` | Added to the column in one statement; negative subtracts; absent means 1 |
| `column` | yes | `string` | The number or integer column to add to |
| `filter` | yes | `Filter` | Rows to increment; an empty filter is refused |
| `filter.filters` | yes | `array or null` | — |
| `filter.groups` | no | `array or null` | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all |
| `filter.type` | yes | `string` | — |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `IncrementRowsOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `IncrementRowsOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `matched` | yes | `integer` | — |
| `rows` | yes | `array or null` | — |

Request (minimal — required fields only):

```json
{
  "column": "string",
  "filter": {
    "filters": [
      {
        "columnName": "string",
        "condition": "string",
        "value": null
      }
    ],
    "groups": [
      {
        "filters": [
          {}
        ],
        "groups": [
          {}
        ],
        "type": "string"
      }
    ],
    "type": "string"
  }
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "matched": 0,
  "rows": [
    {}
  ]
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/increment" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"column":"string","filter":{"filters":[{"columnName":"string","condition":"string","value":null}],"groups":[{"filters":[{}],"groups":[{}],"type":"string"}],"type":"string"}}'
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Delete rows (`delete-datastore-rows`)

`DELETE /api/v1/datastores/{id}/rows`

Removes every row matching the filter. An empty filter is refused and removes nothing. One statement, atomic per row on both drivers: the last writer wins and no row lock is taken. Pass ifUpdatedAt — a row's updatedAt exactly as a previous read returned it — to make the delete conditional: the filter must then match exactly one row and the delete lands only if the row is unchanged. A stale stamp answers 409 with the row's current updatedAt in errors[0].value, so the caller retries against the new stamp without a second read.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Request body: `application/json` — `DeleteRowsInputBody` (required)

Request fields:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `filter` | yes | `Filter` | Rows to delete; an empty filter is refused and removes nothing |
| `filter.filters` | yes | `array or null` | — |
| `filter.groups` | no | `array or null` | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all |
| `filter.type` | yes | `string` | — |
| `ifUpdatedAt` | no | `string` | A row's updatedAt exactly as a previous read returned it; when present the filter must match exactly one row and the delete lands only if that row is unchanged |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DeleteRowsOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `DeleteRowsOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `deleted` | yes | `integer` | — |
| `rows` | yes | `array or null` | — |

Request (minimal — required fields only):

```json
{
  "filter": {
    "filters": [
      {
        "columnName": "string",
        "condition": "string",
        "value": null
      }
    ],
    "groups": [
      {
        "filters": [
          {}
        ],
        "groups": [
          {}
        ],
        "type": "string"
      }
    ],
    "type": "string"
  }
}
```

Response (skeleton — every field, placeholder values):

```json
{
  "deleted": 0,
  "rows": [
    {}
  ]
}
```

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"filter":{"filters":[{"columnName":"string","condition":"string","value":null}],"groups":[{"filters":[{}],"groups":[{}],"type":"string"}],"type":"string"}}'
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Clear a datastore (`clear-datastore`)

`POST /api/v1/datastores/{id}/clear`

Removes every row and keeps the schema.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `ClearedDatastoreOutputBody` |
| `default` | Error | `application/problem+json` |

Fields of the `ClearedDatastoreOutputBody` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `deleted` | yes | `integer` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "deleted": 0
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/clear" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Deny — `403` “This embed session cannot manage datastores.” Renaming, dropping, clearing and editing columns reshape the table itself, not its contents.

## Import rows from CSV, JSON or NDJSON (`import-datastore-rows`)

`POST /api/v1/datastores/{id}/rows/import`

Validates every record before writing any row, then writes them in one transaction: a file with a failed row imports nothing and reports each failure with its line number. The body is CSV (text/csv, a header row naming user columns), a JSON array of row objects (application/json) or one row object per line (application/x-ndjson). With upsertOn naming a unique column, each row updates the row that holds its value there, or is inserted when none does: keep an old system's own id in a unique column to import it and re-run the import safely. With async=true the shape is checked in the request, which answers 202 with an import job, and the rows are validated and written in the background; get-datastore-import reads the job's state, counts and per-row report. A synchronous body may be 5 MiB, an asynchronous one 16 MiB.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `upsertOn` | query | no | string | A unique column the file carries: each row updates the row holding the same value there, or is inserted when none does. Every row needs a value in it, and the file may name each value once |
| `async` | query | no | boolean | Validate the file's shape, answer 202 with an import job, and import in the background; poll get-datastore-import for its state and per-row report. Required for a body over 5 MiB |

Request body: `application/json`, `application/x-ndjson`, `text/csv` (required)

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | The import ran in the request: its per-row report. | `application/json` — `CSVImportReport` |
| `202` | async=true: the import job, queued. Poll get-datastore-import for its outcome. | `application/json` — `DatastoreImportJobResource` |
| `default` | Error | `application/problem+json` |

Fields of the `CSVImportReport` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `failed` | yes | `array or null` | — |
| `inserted` | yes | `integer` | — |
| `skipped` | yes | `integer` | — |
| `updated` | yes | `integer` | — |

Response (skeleton — every field, placeholder values):

```json
{
  "failed": [
    {
      "column": "string",
      "line": 0,
      "reason": "string",
      "severity": "string"
    }
  ],
  "inserted": 0,
  "skipped": 0,
  "updated": 0
}
```

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/import" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Get an import job (`get-datastore-import`)

`GET /api/v1/datastores/{id}/rows/import/{jobId}`

Reads an asynchronous import's job: its state (queued, running, succeeded or failed), its counts, and the per-row report a synchronous import would have answered with. A job that succeeded wrote all its rows; any other job wrote none. A job whose server stopped before it finished reads failed, with a reason saying so. Finished jobs are kept for 7 days.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `jobId` | path | yes | string | Import job identifier, from import-datastore-rows with async=true |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `DatastoreImportJobResource` |
| `default` | Error | `application/problem+json` |

Fields of the `DatastoreImportJobResource` body:

| Field | Required | Type | Description |
| --- | --- | --- | --- |
| `createdAt` | yes | `string` | — |
| `datastoreId` | yes | `string` | — |
| `error` | no | `string` | Why a failed job wrote nothing |
| `failed` | yes | `array or null` | The rows that kept the file out, each with its line, column and reason; empty while pending and on success |
| `finishedAt` | no | `string` | — |
| `format` | yes | `string` | — |
| `id` | yes | `string` | The job's identifier, for get-datastore-import |
| `inserted` | yes | `integer` | — |
| `records` | yes | `integer` | Rows the file holds, refused ones included and blank lines not |
| `skipped` | yes | `integer` | Blank lines passed over |
| `startedAt` | no | `string` | — |
| `state` | yes | `string` | queued and running are pending; a succeeded job wrote every row, a failed one wrote none |
| `updated` | yes | `integer` | — |
| `upsertOn` | no | `string` | The unique column each row upserts on, when the import named one |

Response (skeleton — every field, placeholder values):

```json
{
  "createdAt": "2026-01-02T15:04:05Z",
  "datastoreId": "string",
  "error": "string",
  "failed": [
    {
      "column": "string",
      "line": 0,
      "reason": "string",
      "severity": "string"
    }
  ],
  "finishedAt": "2026-01-02T15:04:05Z",
  "format": "csv",
  "id": "string",
  "inserted": 0,
  "records": 0,
  "skipped": 0,
  "startedAt": "2026-01-02T15:04:05Z",
  "state": "queued",
  "updated": 0,
  "upsertOn": "string"
}
```

:::code

```sh title="curl"
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/import/{jobId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

```ts title="TypeScript"
// import { KilasFlowClient } from "@kilaslab/flow-sdk/server";
const job = await client.importDatastoreRows(datastoreId, ndjson, { format: "ndjson", async: true });
const done = await client.getDatastoreImport(datastoreId, job.id);
```

```go title="Go"
resp, err := http.Get(baseURL + "/api/v1/datastores/" + url.PathEscape(datastoreId) + "/rows/import/" + url.PathEscape(jobId))
```

:::

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Export rows as CSV (`export-datastore-rows`)

`GET /api/v1/datastores/{id}/rows/export`

Streams the datastore's rows as RFC 4180 CSV in id order, one header row plus one record per row.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `includeSystemColumns` | query | no | boolean | Include the id, createdAt and updatedAt columns |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | The datastore's rows as RFC 4180 CSV. | `text/csv` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/export" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Upload a file to a cell (`upload-datastore-file`)

`PUT /api/v1/datastores/{id}/rows/{rowId}/files/{column}`

Stores the request body as the file in one row's file column, replacing the file the cell held, and returns the row. The file's type is read from its bytes; the Content-Type header only refines what the bytes cannot tell (text/csv over text/plain, a .docx over a zip). A column with an accept list refuses any other type with 415. A file past the server's per-file bound (datastore.max_file_bytes, 10 MiB by default) is refused with 413. The row answers the cell as metadata: id, name, size, mimeType and sha256.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `rowId` | path | yes | integer | Row identifier |
| `column` | path | yes | string | Name of a file column |
| `name` | query | no | string | The file's name, as it should download. A path is reduced to its last element; control characters are dropped; at most 255 bytes are kept. Defaults to "file" |

Request body: `application/octet-stream` (required)

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `object` |
| `default` | Error | `application/problem+json` |

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Download a cell's file (`download-datastore-file`)

`GET /api/v1/datastores/{id}/rows/{rowId}/files/{column}`

Streams the file one row's file column holds. It is always sent as an attachment, with X-Content-Type-Options: nosniff, and a type a browser could run (HTML, SVG, XML, JavaScript) is sent as application/octet-stream. A cell that holds no file answers 404.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `rowId` | path | yes | integer | Row identifier |
| `column` | path | yes | string | Name of a file column |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | The file's bytes. | `application/octet-stream` |
| `default` | Error | `application/problem+json` |

```sh
curl -X GET "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:read` (every other datastore scope carries it). On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.

## Clear a cell's file (`clear-datastore-file`)

`DELETE /api/v1/datastores/{id}/rows/{rowId}/files/{column}`

Empties one row's file cell and deletes its file, and returns the row. Clearing an empty cell changes nothing.

Parameters:

| Name | In | Required | Type | Description |
| --- | --- | --- | --- | --- |
| `id` | path | yes | string | Datastore identifier |
| `rowId` | path | yes | integer | Row identifier |
| `column` | path | yes | string | Name of a file column |

Responses:

| Status | Description | Body |
| --- | --- | --- |
| `200` | OK | `application/json` — `object` |
| `default` | Error | `application/problem+json` |

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

Embed: Allow with `datastore:write`. On the session’s own datastore only: the handler answers another datastore’s id with `404`, not `403`, so a session cannot probe ids.
