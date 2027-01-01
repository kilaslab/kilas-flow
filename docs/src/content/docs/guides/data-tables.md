---
title: Data tables
description: Tables that your workflows and your backend share. Column types, rules, filters, files and imports.
---

A data table keeps rows between runs. Workflows read and write it with the **Data
table** node, AI agents with a tool, and your backend over the API. The API calls it a
*datastore*.

## Make a table

In the dashboard, open **Data tables**, press **New data table**, then **Add column**
for each column. **Add row** and a click on a cell edit the rows. **Import** and
**Export** take and give CSV.

![The Data tables page: 1, Data tables in the menu. 2, New data table](../../../assets/guides/data-tables-light.webp)

![An orders table with three rows: 1, Add column. 2, Add row. 3, Create REST API](../../../assets/guides/data-table-light.webp)

![The Add column dialog, with the list of column types open](../../../assets/guides/data-column-light.webp)

A column's name starts with a letter and holds letters, digits and underscores, at most
63. KilasFlow fills in `id`, `createdAt` and `updatedAt` itself.

Over the API, one request makes the table with its columns, and another adds a row:

```bash
curl -X POST "$KILASFLOW_HOST/api/v1/datastores" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name": "orders", "columns": [
        {"name": "email", "type": "string", "required": true},
        {"name": "status", "type": "options", "options": ["open", "paid"], "default": "open"},
        {"name": "total", "type": "decimal"},
        {"name": "seats", "type": "integer"}]}'

curl -X POST "$KILASFLOW_HOST/api/v1/datastores/$ID/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" -H 'Content-Type: application/json' \
  -d '{"values": {"email": "ada@example.com", "total": "12.50", "seats": 3}}'
```

The [CLI](/reference/cli/) has `kilasflow datastore …`, and the [SDK](/guides/sdk/) has
the same methods. The operator sets how many tables, columns and rows a workspace may
have, with [`datastore.*`](/operate/configuration-reference/#datastore).

## Use it in a workflow

The **Data table** node does one operation on one table, once for each incoming item:

| Operation | What it does | What it puts out |
| --- | --- | --- |
| **Insert** | Adds a row. | The new row. |
| **Get** | Reads the rows that match, or any row without conditions. At most 50 for each incoming item (**Limit per input row**), unless **Return all** is on. **Order by** sorts by up to five columns. | One item per row. |
| **Update** | Changes the matching rows. | The changed rows. |
| **Upsert** | Changes the matching rows, or adds one when none matches. | The changed or new rows. |
| **Increment** | Adds an amount to a `number` or `integer` column. A negative amount subtracts, and an empty cell counts as zero. | The rows with their new value. |
| **Delete** | Deletes the matching rows. | The deleted rows. |
| **If exists** | Asks whether a row matches. | *Row found*: the first row that matched. *No row*: the item that came in. |
| **If not exists** | Asks the same the other way round. | *No row* or *Row found*: the item that came in. |

The operations of the **Table** resource make, list, rename, clear and delete whole
tables.

- Every operation but Insert and Get needs at least one condition.
- **Must match** is *Any condition* unless you set it to *All conditions*.
- An operation that finds nothing puts out no item, and the nodes after it are skipped.
  Turn on **Always output data** in the node's settings to run them anyway.
- For a counter or a stock level, use Increment. Get followed by Update loses changes
  when [two runs write at once](/concepts/datastore-concurrency/).
- Two runs that Upsert at once can both add the row, unless the condition is on `id` or
  on one unique column.

An AI agent uses a **Data table Tool**. You choose the table and the one operation it
may do, and the model fills in the rest.

### Which field fills which column

![The settings of a Data table node: 1, Operation. 2, the table. 3, a value for each column](../../../assets/guides/node-data-table-light.webp)

**Columns** fills the row for Insert, Update and Upsert. Set to manual, you give each
column a value or an expression: type `{{` in a column, or use its **Fixed/Expression**
switch. A column you never fill in is not written, and neither is one you clear, except
text: an empty text is saved as empty. Set to automatic, each incoming field goes into the
column of the same name:

- Case, spaces, underscores and hyphens don't matter, so "Full name" fills `full_name`
  and "E-mail" fills `email`. An exact name comes first.
- Two fields that could fill one column are both left out, and so is one field that
  could fill two. Map those manually.
- A column with no field keeps its default, or its value on an update.

Values that come as text, as from a CSV file or a form, are converted: `"2"` fills a number
or integer column, `"true"` a boolean one, and an empty text leaves such a column or a date
empty. The number 5 fills a `string` column as `5`. What can be read in two ways or loses
something is refused: `"1.500"`, `"0812"`, or `"2.5"` for an integer. Conditions convert in the
same way, but an empty text stays refused. The REST API converts nothing.

When no field matches any column, the step fails and names the fields. When some match,
the run succeeds and says which fields it did not save.

### What is checked when you switch it on

Activating a workflow, or publishing a version, warns about each Data table step that its
table will refuse:

- a value that doesn't fit the column, such as `tomorrow` in a `dateOnly` column
- a column or a table that is no longer there, or a required column that gets no value
- a condition that doesn't fit the column's type, such as `many` for a number (`10` as text is read as the number)
- an expression saved as plain text

The workflow is active all the same, so you can correct the step or the table. A value from
an expression or from an AI agent is only known during a run, so nothing is said about it.
Over the API, the warnings are the `notices` of the answer to `activate` and `publish`.

## Serve it as an API

**Create REST API**, on the table's page, makes a workflow that lists, reads, creates,
changes and deletes the rows at `/v1/<path>`. Nothing is live until you activate it. See
[A REST API from a data table](/concepts/api-endpoints/#a-rest-api-from-a-data-table).

## Column types

| Type | Holds | Sent and read as |
| --- | --- | --- |
| `string` | Text. | A JSON string. |
| `number` | A floating-point number. | A JSON number. |
| `boolean` | `true` or `false`. | A JSON boolean. |
| `date` | An instant in time. `datetime` is an alias. | An RFC 3339 string, read back in UTC. See [below](#dates-without-an-offset) for one without an offset. |
| `integer` | A whole number within ±(2^53 − 1). | A JSON number. `3.0` is accepted, `3.5` is refused. |
| `decimal` | An exact decimal with at most 38 digits. | Send `"12.50"` or a number, and read back `"12.5"`. |
| `dateOnly` | A calendar day, such as a birthday, with no time zone. | `"YYYY-MM-DD"`. |
| `options` | One of the column's allowed values. | A JSON string that matches one exactly. |
| `json` | Any JSON document. | The document itself. |
| `reference` | The id of a row in a data table of the same workspace. | A JSON number. |
| `file` | One uploaded file. | The file's name, size and type. See [File columns](#file-columns). |

### Dates without an offset

`2026-02-01` and `2026-02-01 08:00` don't say which moment they are. In a `date` column:

| Where | Read in |
| --- | --- |
| Data table node and agent tool | The workflow's time zone, in values and in conditions. Steps saved before 0.2.0 read UTC while *Results as before 0.2.0* is on in their **Settings**. |
| Import in the editor | Your browser's time zone, the one the table shows dates in. |
| Import over the API, the SDK or the CLI | UTC, or the zone you give in `timezone` (`--timezone` in the CLI). |
| Rows and filters over the API | UTC. Send an offset: `2026-02-01T08:00:00+07:00`. |

## Rules for a column

Set these when you create the column. Afterwards you can rename it, make it unique or
not unique, and delete it. For any other change, add a new column and move the values.

| Rule | What it does | Not for |
| --- | --- | --- |
| Required | Refuses `null`, and an insert without a value unless there is a default. An empty string is a value. A table that has rows needs a default to add one. | `file` |
| Default | Fills the column when an insert leaves it out. An insert that sends `null` stores `null`. | `reference`, `file` |
| Unique | Refuses a second row with the same [non-empty value](/concepts/datastore-concurrency/#unique-columns). | `boolean`, `json`, `file` |
| Options | The allowed values of an `options` column: 1 to 100, each at most 255 bytes. | other types |

A write that breaks a rule is refused with `422`, and `detail` names the column. A value
that a unique column already holds gets `409`.

### References

A `reference` column names the table it points into. A row id that is not there is
refused with `422`. What a delete does depends on the column:

- **Optional reference:** the row that pointed there stays, and its cell becomes `null`.
- **Required reference:** the delete is refused with `409` while any row points there.
  Clearing the table is refused too.
- **A whole table** cannot be deleted while another table has a column that points into
  it. Delete that column first.

## File columns

A `file` column holds one file per row. Every read of the row gives its metadata, never
its bytes, and an empty cell is `null`:

```json
{ "id": "file_…", "name": "invoice-0042.pdf", "size": 48213, "mimeType": "application/pdf", "sha256": "9f2c…" }
```

| Request to `/api/v1/datastores/{id}/rows/{rowId}/files/{column}` | What it does | Scope |
| --- | --- | --- |
| `PUT` with the bytes as the body and `?name=` | Uploads a file and deletes the one it replaces. Answers the row. | `datastore:write` |
| `GET` | Downloads the file, always as an attachment. `X-File-SHA256` has its digest. | `datastore:read` |
| `DELETE` | Empties the cell and deletes the file. | `datastore:write` |

- An insert or update that sets a file cell is refused with `422`, and an import lists
  the row as refused. The Data table node and the agent tool can only read the metadata.
- One file is at most 10 MiB (`datastore.max_file_bytes`), and never more than
  `binary.max_bytes`. A larger one gets `413`.
- The type is read from the bytes, not from what the client says. To limit it, give the
  column `accept`, with up to 50 media types. Another type gets `415`:

  ```json
  { "name": "invoice", "type": "file", "accept": ["application/pdf", "image/*"] }
  ```

  A range such as `image/*` never admits SVG, HTML, XML or script. To allow one, name
  it.
- HTML, SVG, XML and JavaScript download as `application/octet-stream`, so a browser
  does not run them.
- The server needs `binary.root`. Without it, adding a file column is refused with
  `422`, and an upload or download gets `503`.
- The file is deleted with its row, column, table or tenant.

## Filter rows

"Status is open and (tier is pro or seats over 10)" is one condition and one group:

```json
{
  "type": "and",
  "filters": [{ "columnName": "status", "condition": "eq", "value": "open" }],
  "groups": [{
    "type": "or",
    "filters": [
      { "columnName": "tier", "condition": "eq", "value": "pro" },
      { "columnName": "seats", "condition": "gt", "value": 10 }
    ]
  }]
}
```

A filter nests at most 4 levels deep and holds at most 100 conditions. A group with no
conditions is refused, and so is a write without any condition. In the node, a write also fails
when the expression in a condition comes to nothing: type an empty value without an expression
to mean it.

| Where | How to give it |
| --- | --- |
| HTTP API | The `filter` query parameter to list and count, the `filter` body field to update, upsert, increment and delete. |
| SDK | `datastoreFilter(type, conditions, groups)`, passed to `listDatastoreRows`, `countDatastoreRows` or a row write. |
| Data table node | *Conditions*, *Must match* and *Condition groups*. Only the values take expressions. |
| Agent tool | The model gives `match`, `conditions` and one level of `groups` to read. You set the conditions of a tool that writes. |

The conditions are `eq`, `neq`, `gt`, `gte`, `lt`, `lte`, `like`, `ilike`, `isEmpty` and
`isNotEmpty`. Some columns take fewer:

- A `file` column takes only `isEmpty` and `isNotEmpty`, and a `json` column no `gt`,
  `gte`, `lt` or `lte`. You cannot sort by either.
- `integer`, `decimal`, `dateOnly` and `reference` columns take no `like` or `ilike`.
- In a `date` column they match the date in UTC, written `2026-02-01 13:45:00.000`. So
  `2026-02-01%` is that day.

### Read rows over the API

`GET /api/v1/datastores/{id}/rows` takes these query parameters, all optional:

| Parameter | Meaning |
| --- | --- |
| `filter` | The filter as JSON. |
| `columnName`, `condition`, `value`, `match` | A short form without groups. Repeat the first three together for each condition. `isEmpty` and `isNotEmpty` take no value: leave `value` empty. You may leave it out when every condition is one of those two. `match` is `Any condition`, the default, or `All conditions`. Not together with `filter`. |
| `sort` | `column`, `column:asc` or `column:desc`, repeated for at most 5. Ties come in id order. An empty cell comes first ascending and last descending. |
| `select` | A column to return, repeated, at most 100. `id`, `createdAt` and `updatedAt` always come back. |
| `limit`, `cursor` | The page size, at most 100, and the `nextCursor` of the page before. Keep the same sort. |

```bash
curl -G "$KILASFLOW_HOST/api/v1/datastores/$ID/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  --data-urlencode 'filter={"type": "and", "filters": [{"columnName": "status", "condition": "eq", "value": "open"}]}' \
  -d sort=total:desc -d select=email -d select=total
```

`GET /api/v1/datastores/{id}/rows/count` takes the same filter and gives the number of
rows. Every endpoint is in the [datastores reference](/reference/api/datastores/).

## Import rows

`POST /api/v1/datastores/{id}/rows/import` picks the format by `Content-Type`:

| `Content-Type` | The body |
| --- | --- |
| `text/csv` (or none) | A header row with the column names, then one record per line. |
| `application/json` | An array of row objects: `[{"email": "ada@example.com", "visits": 3}, ...]`. |
| `application/x-ndjson` | One row object per line. |

One bad row stops the whole file, and nothing is written. The answer is still `200`, and
lists each refused row with its line, column and reason. A file with more rows than the
table may hold gets `422`.

To run an import again without duplicates, keep the other system's id in a unique column
and name that column in `upsertOn`. Each row then updates the one that has its id, or is
added. Every row needs an id, and each id may come once in a file.

In a CSV:

- The file is UTF-8 text (in Excel, save it as **CSV UTF-8**). Cells are separated by commas,
  or by semicolons or tabs when the header is.
- The second of two columns called `phone` goes into the column `phone_1`. Without one the file is
  refused.
- An empty cell is `null`. In a `string` column it is empty text, unless the column is unique.
  In a required column it takes the default, or the row is refused when there is none.
- A day is written `2026-12-31`, a reference is a row id, and a `json` cell is JSON
  text, such as `{"a":1}` or `"text"` with its quotes.
- A date without an offset is UTC. Add `timezone=Asia/Jakarta` when the file was written in
  that zone. This goes for JSON too.
- A `file` cell must be empty. Upload the file to its row afterwards. This also goes for
  an exported file: empty its `file` cells before you import it.

JSON values are not converted. A `string` column needs a JSON string, and a `number`
column a JSON number.

### Large files

An import takes at most 5 MiB. Add `async=true` to send up to 16 MiB. The answer is then
`202` with a job, and the rows are written in the background:

```bash
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/$ID/rows/import?async=true&upsertOn=externalId" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "Content-Type: application/x-ndjson" \
  --data-binary @contacts.ndjson
```

`GET /api/v1/datastores/{id}/rows/import/{jobId}` reads the job. Its `state` is
`queued`, `running`, `succeeded`, or `failed` when no row was written. `error` says why,
and `failed` lists the refused rows. `records`, `inserted`, `updated` and `skipped` are
counts. Importing and reading a job both need the `datastore:write` scope.

A tenant may have 3 imports pending at once, and a server 8. In a container, files of
more than 1 MiB also share an eighth of its memory, though one is always taken. The next
one gets `429` until one ends. If the server stops during an import, the job reads `failed`, and you
can send the file again. Finished jobs are kept for 7 days.
