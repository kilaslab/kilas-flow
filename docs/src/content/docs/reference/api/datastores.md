---
title: Datastores
description: "Data tables: their columns, rows and files, import from CSV, JSON or NDJSON, and export to CSV."
sidebar:
  order: 14
---

<!-- Generated from the OpenAPI document of a real server by scripts/generate-api-reference.mjs. Do not edit by hand. -->

## List datastores

`GET /api/v1/datastores` (`list-datastores`)

Returns one page of data tables, in name order. The next page's cursor is in the X-Next-Cursor response header, empty on the last page.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `limit` | query | integer | Maximum datastores to return (default 100). |
| `cursor` | query | string | Opaque cursor from the previous page's X-Next-Cursor header. |

**Answers** `200`:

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

## Create a datastore

`POST /api/v1/datastores` (`create-datastore`)

Creates a data table; columns are added afterwards.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "name": "customers",
  "columns": [
    {
      "name": "email",
      "type": "string"
    },
    {
      "name": "plan",
      "type": "string"
    }
  ]
}'
```

| Body field | Type | Description |
| --- | --- | --- |
| `columns` | array of object | User columns; empty means system columns only. |
| `columns[].accept` | array of string | Media types a file column accepts, each type/subtype (application/pdf) or type/\* (image/\*); a range never admits HTML, SVG, XML or script, which must be named. Empty accepts any type. Only for file columns. |
| `columns[].default` | any | Value an inserted row takes when it gives none; it must fit the column type. Not for reference columns. |
| `columns[].name` | string, required | Column name. |
| `columns[].options` | array of string | Allowed values of an options column, 1 to 100, each at most 255 bytes. Only for options columns. |
| `columns[].references` | string | Id of the data table in the same workspace a reference column points into; the column holds that table's row ids. Only for reference columns. |
| `columns[].required` | boolean | Every row must hold a value. Adding a required column to a table that has rows needs a default. |
| `columns[].type` | string, required | Column type: string, number, integer, decimal, boolean, date (an instant; datetime is an alias), dateOnly (a calendar day, YYYY-MM-DD), options, json, reference or file (one uploaded file per row; needs binary storage). |
| `columns[].unique` | boolean | Refuse a second row with the same non-empty value. Not for boolean or json columns. |
| `name` | string, required | Display name. |

**Answers** `201`:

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

## Get a datastore

`GET /api/v1/datastores/{id}` (`get-datastore`)

Returns one data table with its columns.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

**Answers** `200` with the same body as [Create a datastore](#create-a-datastore).

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Draft a REST API for a datastore

`GET /api/v1/datastores/{id}/endpoint-workflow` (`get-datastore-endpoint-workflow`)

Returns a workflow draft that serves the data table as a REST resource: list (keyset pages), get, create, update and delete, each an API Endpoint with a request schema built from the table's columns. Nothing is saved; create the draft with POST /workflows and activate it.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/endpoint-workflow" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `resource` | query | string | Path segment the API is served under, such as products: 1 to 40 lower-case letters, digits or hyphens, starting with a letter. Empty derives it from the table's name. |
| `version` | query | string | Endpoint version, v1 when empty. |
| `authentication` | query | string | apiKey (the default) answers callers holding one of the workspace's endpoint keys; none answers anyone. Other modes need a credential and are chosen in the editor. One of `apiKey` or `none`. |
| `operations` | query | string | Comma-separated subset of list, get, create, update and delete. Empty means all five. |

**Answers** `200`:

```json
{
  "document": {
    "baseVersionId": "string",
    "connections": [
      {
        "id": "string",
        "kind": "string",
        "source": {
          "nodeId": "string",
          "port": "string"
        },
        "target": {
          "nodeId": "string",
          "port": "string"
        }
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
        "position": {
          "x": 0,
          "y": 0
        },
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

| Field | Description |
| --- | --- |
| `document` | A workflow draft that serves the table as a REST resource. Nothing is saved: create it with POST /workflows, then activate it. |
| `document.baseVersionId` | Latest version ID the editor saved from; a save from a stale revision is refused with 409. |
| `document.pinData` | Node output the author pinned, keyed by node name: a manual run feeds a node's pinned items as its output instead of executing the node; every other run ignores them. |
| `document.tags` | Optional labels that group workflows. At most 20; each 1 to 24 characters with no leading or trailing whitespace, no comma and no control character; unique ignoring case. Order and case are kept. The list filters by one with ?tag=. |

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Rename a datastore

`PUT /api/v1/datastores/{id}` (`rename-datastore`)

Renames a data table; columns change through the column endpoints.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"clients"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `name` | string, required | New display name. |

**Answers** `200` with the same body as [Create a datastore](#create-a-datastore).

## Delete a datastore

`DELETE /api/v1/datastores/{id}` (`delete-datastore`)

Removes a data table and every row it holds.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

**Answers** `204` with no body.

## Add a column

`POST /api/v1/datastores/{id}/columns` (`add-datastore-column`)

Appends one user column to a data table.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/columns" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"visits","type":"number"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `accept` | array of string | Media types a file column accepts, each type/subtype (application/pdf) or type/\* (image/\*); a range never admits HTML, SVG, XML or script, which must be named. Empty accepts any type. Only for file columns. |
| `default` | any | Value an inserted row takes when it gives none; it must fit the column type. Not for reference columns. |
| `name` | string, required | Column name. |
| `options` | array of string | Allowed values of an options column, 1 to 100, each at most 255 bytes. Only for options columns. |
| `references` | string | Id of the data table in the same workspace a reference column points into; the column holds that table's row ids. Only for reference columns. |
| `required` | boolean | Every row must hold a value. Adding a required column to a table that has rows needs a default. |
| `type` | string, required | Column type: string, number, integer, decimal, boolean, date (an instant; datetime is an alias), dateOnly (a calendar day, YYYY-MM-DD), options, json, reference or file (one uploaded file per row; needs binary storage). |
| `unique` | boolean | Refuse a second row with the same non-empty value. Not for boolean or json columns. |

**Answers** `200`:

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

Can be missing: `accept`, `default`, `options`, `references`, `required`, `unique`.

| Field | Description |
| --- | --- |
| `accept` | Media types a file column accepts (type/subtype or type/\*); empty accepts any. |
| `default` | Value an inserted row takes when it gives none. |
| `options` | Allowed values of an options column, in display order. |
| `references` | Id of the data table a reference column points into. |
| `required` | Every row must hold a value: an insert needs one (or the default) and no write may set it to null. |
| `unique` | No two rows may hold the same non-empty value. |

## Rename a column

`PUT /api/v1/datastores/{id}/columns/{name}` (`rename-datastore-column`)

Renames one user column of a data table.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"name":"tier"}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `name` | path | string, required | Column name. |

| Body field | Type | Description |
| --- | --- | --- |
| `name` | string, required | New column name. |

**Answers** `200` with the same body as [Add a column](#add-a-column).

## Make a column unique

`PUT /api/v1/datastores/{id}/columns/{name}/unique` (`set-datastore-column-unique`)

Makes one user column refuse repeated values, or allow them again. Making a column unique over rows that already repeat a value answers 409 and changes nothing.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}/unique" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"unique":false}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `name` | path | string, required | Column name. |

| Body field | Type | Description |
| --- | --- | --- |
| `unique` | boolean, required | true to refuse repeated values, false to allow them again. |

**Answers** `200` with the same body as [Add a column](#add-a-column).

## Delete a column

`DELETE /api/v1/datastores/{id}/columns/{name}` (`delete-datastore-column`)

Removes one user column from a data table.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/columns/{name}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `name` | path | string, required | Column name. |

**Answers** `204` with no body.

## Insert a row

`POST /api/v1/datastores/{id}/rows` (`insert-datastore-row`)

Writes one row and reads it back. Send Idempotency-Key to make a retry safe.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{"values":{"email":"ada@example.com","plan":"pro"}}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `Idempotency-Key` | header | string | Makes a retry safe. See [Idempotent requests](/guides/idempotency/). |

| Body field | Type | Description |
| --- | --- | --- |
| `values` | object, required | User column values keyed by column name. |

**Answers** `201` with a JSON object.

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Get a row

`GET /api/v1/datastores/{id}/rows/{rowId}` (`get-datastore-row`)

Returns one row by id.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `rowId` | path | integer, required | Row identifier. |

**Answers** `200` with a JSON object.

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## List rows

`GET /api/v1/datastores/{id}/rows` (`list-datastore-rows`)

Returns one page of rows with the cursor for the next, in id order or in the order the sort keys give with id as the final tiebreaker. Paging is keyset, so rows written while a client pages never shift onto a page already read.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `limit` | query | integer | Page size; clamped to the store maximum. |
| `cursor` | query | string | Opaque cursor from a previous page. |
| `match` | query | string | Any condition matches any, All conditions matches all; default Any condition. |
| `columnName` | query | array of string | Filter column, repeated; zipped with condition and value by position. |
| `condition` | query | array of string | Filter operator, repeated. |
| `value` | query | array of string | Filter value as JSON, repeated; unquoted text stays a string. Send one for every condition, empty for isEmpty and isNotEmpty; leave it out only when every condition is one of those two. |
| `filter` | query | string | A whole filter as JSON, {type, filters, groups}, for nested AND/OR groups (at most 4 levels deep and 100 conditions); use it instead of the repeated triples, not beside them. |
| `sort` | query | array of string | Sort key as column or column:asc or column:desc, repeated or comma-separated, at most 5; id ascending breaks ties. NULL sorts first ascending and last descending. A cursor is valid only with the sort that issued it. |
| `select` | query | array of string | Columns to return, repeated or comma-separated, at most 100; id, createdAt and updatedAt are always returned. Absent returns every column. |

**Answers** `200`:

```json
{
  "items": [
    {}
  ],
  "nextCursor": "string"
}
```

Can be missing: `nextCursor`.

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Count rows

`GET /api/v1/datastores/{id}/rows/count` (`count-datastore-rows`)

Returns how many rows match the filter, with the same filter parameters list-datastore-rows takes; without a filter it counts the whole table. A count and a listing taken at different moments can differ when rows are written in between.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/count" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `match` | query | string | Any condition matches any, All conditions matches all; default Any condition. |
| `columnName` | query | array of string | Filter column, repeated; zipped with condition and value by position. |
| `condition` | query | array of string | Filter operator, repeated. |
| `value` | query | array of string | Filter value as JSON, repeated; unquoted text stays a string. Send one for every condition, empty for isEmpty and isNotEmpty; leave it out only when every condition is one of those two. |
| `filter` | query | string | A whole filter as JSON, {type, filters, groups}, for nested AND/OR groups (at most 4 levels deep and 100 conditions); use it instead of the repeated triples, not beside them. |

**Answers** `200`:

```json
{
  "count": 0
}
```

| Field | Description |
| --- | --- |
| `count` | Rows matching the filter; every row when there is none. |

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Update rows

`PUT /api/v1/datastores/{id}/rows` (`update-datastore-rows`)

Sets columns on every row matching the filter.

One statement, atomic per row on both drivers: concurrent writers never interleave inside a row and the last writer wins; no row lock is taken. Pass ifUpdatedAt — a row's updatedAt exactly as a previous read returned it — to make the write conditional: the filter must then match exactly one row and the write lands only if the row is unchanged. A stale stamp answers 409 with the row's current updatedAt in errors[0].value, so the caller retries against the new stamp without a second read.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "filter": {
    "type": "and",
    "filters": [
      {
        "columnName": "email",
        "condition": "eq",
        "value": "ada@example.com"
      }
    ]
  },
  "values": {
    "plan": "free"
  }
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `filter` | object, required | Rows to update; an empty filter is refused. |
| `filter.filters` | array of object, required |  |
| `filter.filters[].columnName` | string, required |  |
| `filter.filters[].condition` | string, required |  |
| `filter.filters[].value` | any |  |
| `filter.groups` | array of object | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all. |
| `filter.type` | string, required |  |
| `ifUpdatedAt` | string | A row's updatedAt exactly as a previous read returned it; when present the filter must match exactly one row and the write lands only if that row is unchanged. |
| `values` | object, required | Columns to set. |

**Answers** `200`:

```json
{
  "matched": 0,
  "rows": [
    {}
  ]
}
```

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Upsert rows

`POST /api/v1/datastores/{id}/rows/upsert` (`upsert-datastore-row`)

Updates every row matching the filter, or inserts one row when nothing matches.

When the filter is exactly one condition, id equals a value between 1 and 9007199254740991, this is a single INSERT ... ON CONFLICT statement on both drivers: it never inserts the same id twice and a missing id is created at exactly that id. The same holds for exactly one eq condition with a non-empty value on a unique column: one statement that inserts the key once and updates it after. Matched on any other column it is read-then-write in no single transaction, so two concurrent upserts against the same filter may both insert. A counter or flag that must not lose writes uses increment. Send Idempotency-Key to make a retry safe.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/upsert" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "filter": {
    "type": "and",
    "filters": [
      {
        "columnName": "email",
        "condition": "eq",
        "value": "ada@example.com"
      }
    ]
  },
  "values": {
    "email": "ada@example.com",
    "plan": "pro"
  }
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `Idempotency-Key` | header | string | Makes a retry safe. See [Idempotent requests](/guides/idempotency/). |

| Body field | Type | Description |
| --- | --- | --- |
| `filter` | object, required | Rows to match; on no match one row is inserted. |
| `filter.filters` | array of object, required |  |
| `filter.filters[].columnName` | string, required |  |
| `filter.filters[].condition` | string, required |  |
| `filter.filters[].value` | any |  |
| `filter.groups` | array of object | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all. |
| `filter.type` | string, required |  |
| `values` | object, required | Columns to set or to insert with. |

**Answers** `200`:

```json
{
  "inserted": false,
  "matched": 0,
  "rows": [
    {}
  ]
}
```

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Increment rows

`POST /api/v1/datastores/{id}/rows/increment` (`increment-datastore-rows`)

Adds amount (default 1, may be negative) to a number column on every matching row in one statement, atomic per row on both drivers, and returns each row as that statement left it. A NULL cell counts as zero. Concurrent increments never lose a write.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/increment" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "filter": {
    "type": "and",
    "filters": [
      {
        "columnName": "email",
        "condition": "eq",
        "value": "ada@example.com"
      }
    ]
  },
  "column": "visits",
  "amount": 1
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `amount` | number | Added to the column in one statement; negative subtracts; absent means 1. |
| `column` | string, required | The number or integer column to add to. |
| `filter` | object, required | Rows to increment; an empty filter is refused. |
| `filter.filters` | array of object, required |  |
| `filter.filters[].columnName` | string, required |  |
| `filter.filters[].condition` | string, required |  |
| `filter.filters[].value` | any |  |
| `filter.groups` | array of object | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all. |
| `filter.type` | string, required |  |

**Answers** `200`:

```json
{
  "matched": 0,
  "rows": [
    {}
  ]
}
```

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Delete rows

`DELETE /api/v1/datastores/{id}/rows` (`delete-datastore-rows`)

Removes every row matching the filter.

An empty filter is refused and removes nothing. One statement, atomic per row on both drivers: the last writer wins and no row lock is taken. Pass ifUpdatedAt — a row's updatedAt exactly as a previous read returned it — to make the delete conditional: the filter must then match exactly one row and the delete lands only if the row is unchanged. A stale stamp answers 409 with the row's current updatedAt in errors[0].value, so the caller retries against the new stamp without a second read.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/json" \
  -d '{
  "filter": {
    "type": "and",
    "filters": [
      {
        "columnName": "email",
        "condition": "eq",
        "value": "ada@example.com"
      }
    ]
  }
}'
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

| Body field | Type | Description |
| --- | --- | --- |
| `filter` | object, required | Rows to delete; an empty filter is refused and removes nothing. |
| `filter.filters` | array of object, required |  |
| `filter.filters[].columnName` | string, required |  |
| `filter.filters[].condition` | string, required |  |
| `filter.filters[].value` | any |  |
| `filter.groups` | array of object | Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all. |
| `filter.type` | string, required |  |
| `ifUpdatedAt` | string | A row's updatedAt exactly as a previous read returned it; when present the filter must match exactly one row and the delete lands only if that row is unchanged. |

**Answers** `200`:

```json
{
  "deleted": 0,
  "rows": [
    {}
  ]
}
```

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Clear a datastore

`POST /api/v1/datastores/{id}/clear` (`clear-datastore`)

Removes every row and keeps the schema.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/clear" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |

**Answers** `200`:

```json
{
  "deleted": 0
}
```

## Import rows from CSV, JSON or NDJSON

`POST /api/v1/datastores/{id}/rows/import` (`import-datastore-rows`)

Validates every record before writing any row, then writes them in one transaction: a file with a failed row imports nothing and reports each failure with its line number.

The body is CSV (text/csv, a header row naming user columns), a JSON array of row objects (application/json) or one row object per line (application/x-ndjson). With upsertOn naming a unique column, each row updates the row that holds its value there, or is inserted when none does: keep an old system's own id in a unique column to import it and re-run the import safely. With async=true the shape is checked in the request, which answers 202 with an import job, and the rows are validated and written in the background; get-datastore-import reads the job's state, counts and per-row report. A synchronous body may be 5 MiB, an asynchronous one 16 MiB.

```sh
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/import" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: text/csv" \
  --data-binary @file
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `upsertOn` | query | string | A unique column the file carries: each row updates the row holding the same value there, or is inserted when none does. Every row needs a value in it, and the file may name each value once. |
| `timezone` | query | string | The IANA time zone of a date that has no offset, such as 2026-02-01 08:00. UTC when left out. A date with an offset keeps it. |
| `async` | query | boolean | Validate the file's shape, answer 202 with an import job, and import in the background; poll get-datastore-import for its state and per-row report. Required for a body over 5 MiB. |

**Body**: `application/json`, `application/x-ndjson` or `text/csv`.

**Answers** `200`: The import ran in the request: its per-row report.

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

**Answers** `202`: async=true: the import job, queued. Poll get-datastore-import for its outcome.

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

Can be missing: `error`, `finishedAt`, `startedAt`, `upsertOn`.

| Field | Description |
| --- | --- |
| `error` | Why a failed job wrote nothing. |
| `failed` | The rows that kept the file out, each with its line, column and reason; empty while pending and on success. |
| `format` | One of `csv`, `json` or `ndjson`. |
| `id` | The job's identifier, for get-datastore-import. |
| `records` | Rows the file holds, refused ones included and blank lines not. |
| `skipped` | Blank lines passed over. |
| `state` | queued and running are pending; a succeeded job wrote every row, a failed one wrote none. One of `queued`, `running`, `succeeded` or `failed`. |
| `upsertOn` | The unique column each row upserts on, when the import named one. |

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Get an import job

`GET /api/v1/datastores/{id}/rows/import/{jobId}` (`get-datastore-import`)

Reads an asynchronous import's job: its state (queued, running, succeeded or failed), its counts, and the per-row report a synchronous import would have answered with.

A job that succeeded wrote all its rows; any other job wrote none. A job whose server stopped before it finished reads failed, with a reason saying so. Finished jobs are kept for 7 days.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/import/{jobId}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `jobId` | path | string, required | Import job identifier, from import-datastore-rows with async=true. |

**Answers** `200` with the same body as [Import rows from CSV, JSON or NDJSON](#import-rows-from-csv-json-or-ndjson).

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Export rows as CSV

`GET /api/v1/datastores/{id}/rows/export` (`export-datastore-rows`)

Streams the datastore's rows as RFC 4180 CSV in id order, one header row plus one record per row.

```sh
curl "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/export" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `includeSystemColumns` | query | boolean | Include the id, createdAt and updatedAt columns. |

**Answers** `200` with `text/csv`. The datastore's rows as RFC 4180 CSV.

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Upload a file to a cell

`PUT /api/v1/datastores/{id}/rows/{rowId}/files/{column}` (`upload-datastore-file`)

Stores the request body as the file in one row's file column, replacing the file the cell held, and returns the row.

The file's type is read from its bytes; the Content-Type header only refines what the bytes cannot tell (text/csv over text/plain, a .docx over a zip). A column with an accept list refuses any other type with 415. A file past the server's per-file bound (datastore.max_file_bytes, 10 MiB by default) is refused with 413. The row answers the cell as metadata: id, name, size, mimeType and sha256.

```sh
curl -X PUT "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "content-type: application/octet-stream" \
  --data-binary @file
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `rowId` | path | integer, required | Row identifier. |
| `column` | path | string, required | Name of a file column. |
| `name` | query | string | The file's name, as it should download. A path is reduced to its last element; control characters are dropped; at most 255 bytes are kept. Defaults to "file". |

**Body**: `application/octet-stream`.

**Answers** `200` with a JSON object.

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.

## Download a cell's file

`GET /api/v1/datastores/{id}/rows/{rowId}/files/{column}` (`download-datastore-file`)

Streams the file one row's file column holds. It is always sent as an attachment, with X-Content-Type-Options: nosniff, and a type a browser could run (HTML, SVG, XML, JavaScript) is sent as application/octet-stream. A cell that holds no file answers 404.

```sh
curl -o file "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `rowId` | path | integer, required | Row identifier. |
| `column` | path | string, required | Name of a file column. |

**Answers** `200` with `application/octet-stream`. The file's bytes.

**Embed sessions** need `datastore:read`. Another data table’s id answers `404`.

## Clear a cell's file

`DELETE /api/v1/datastores/{id}/rows/{rowId}/files/{column}` (`clear-datastore-file`)

Empties one row's file cell and deletes its file, and returns the row. Clearing an empty cell changes nothing.

```sh
curl -X DELETE "$KILASFLOW_HOST/api/v1/datastores/{id}/rows/{rowId}/files/{column}" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY"
```

| Parameter | In | Type | Description |
| --- | --- | --- | --- |
| `id` | path | string, required | Datastore identifier. |
| `rowId` | path | integer, required | Row identifier. |
| `column` | path | string, required | Name of a file column. |

**Answers** `200` with a JSON object.

**Embed sessions** need `datastore:write`. Another data table’s id answers `404`.
