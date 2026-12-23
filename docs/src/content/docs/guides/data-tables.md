---
title: Data tables
description: Tables that your workflows and your backend share. Column types, rules, filters, and importing CSV or JSON.
---

A data table is a table of rows that KilasFlow keeps for you, so a workflow can
remember something between runs. The API calls it a *datastore*.

Your workflows and your backend share the same rows. A workflow uses the Data
table node, or gives the table to an AI agent as a tool. Your backend uses the
HTTP API or the host SDK. You can also import rows from CSV or JSON.

Give each column a type, and add rules such as "required" or "unique" if you
need them. KilasFlow refuses a write that breaks a rule and names the column. An
import that breaks one writes nothing and lists every refused row.

If several writers change the same row at once, read what a table guarantees in
[Datastore concurrency](/concepts/datastore-concurrency/). Every endpoint is in
the [datastores reference](/reference/api/datastores/).

## Make a table

In the dashboard, open **Data tables** and press **New data table**, then **Add
column** for each column. A column's name starts with a letter and holds letters,
digits and underscores, at most 63. Every table also has `id`, `createdAt` and
`updatedAt`, which KilasFlow fills in. **Add row** and a click on a cell edit the
rows; **Import** and **Export** take and give CSV.

Over the API, one request makes the table with its columns, and another adds a
row:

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

The same work has verbs in the [CLI](/reference/cli/) (`kilasflow datastore …`)
and methods in the [SDK](/guides/sdk/). How many tables, columns and rows a
workspace may have is up to the operator: see
[`datastore.*`](/operate/configuration-reference/#datastore).

## Use it in a workflow

The **Data table** node does one operation on one table, once for each item it
receives:

| Operation | What it does | What it puts out |
| --- | --- | --- |
| **Insert** | Adds a row. | The new row. |
| **Get** | Reads the rows that match the conditions, or any row when there are none. At most 50 for each incoming item (**Limit Per Input Row**), unless **Return All** is on. **Order By** sorts them, by up to five columns. | One item per row. |
| **Update** | Changes the matching rows. | The changed rows. |
| **Upsert** | Changes the matching rows, or adds one when none matches. | The changed or new rows. |
| **Increment** | Adds an amount to a number column of the matching rows. A negative amount subtracts, and an empty cell counts as zero. | The rows with their new value. |
| **Delete** | Deletes the matching rows. | The deleted rows. |
| **If Exists** | Asks whether a row matches. | *Row found*: the first row that matched. *No row*: the item that came in. |
| **If Not Exists** | Asks the same the other way round. | *No row* or *Row found*: the item that came in. |

Every operation but Insert and Get needs at least one condition, so a forgotten
filter never touches the whole table. With **Must Match** left at *Any
Condition*, one matching condition is enough; set it to *All Conditions* when a
row has to meet all of them.

**Columns** fills the row for Insert, Update and Upsert. Automatic takes the
incoming fields whose names are columns; manual sets each column, by a value or an
expression. The operations of the **Table** resource make, list, rename, clear and
delete whole tables.

An operation that finds nothing puts out no item, and the nodes after it are
skipped. Turn on **Always Output Data** in the node's settings if they should run
anyway. In the run history the node shows how many rows it touched and their ids,
not their contents.

For a counter or a stock level, use Increment, never Get followed by Update:
[Writing to one table at once](/concepts/datastore-concurrency/) says why, and how
to make an Upsert safe.

To let an AI agent read or write a table, connect a **Data table Tool** to it. You
choose the table and the one operation it may do, and the model fills in the rest.

## Serve it as an API

**Create REST API**, on the table's page, makes a workflow that lists, reads,
creates, changes and deletes the rows at `/v1/<path>`, and checks each request
against the columns. It asks for the path and whether callers need an endpoint
key. Open the workflow, change what you like, and activate it: nothing is live
before that. [A REST API from a data
table](/concepts/api-endpoints/#a-rest-api-from-a-data-table) has the details.

## Column types

The first four types are n8n's, so a table imported from n8n keeps its
meaning. The rest are KilasFlow's own.

| Type | Holds | Sent and read as |
| --- | --- | --- |
| `string` | Text. | A JSON string. |
| `number` | A floating-point number. | A JSON number. |
| `boolean` | `true` or `false`. | A JSON boolean. |
| `date` | An instant in time. `datetime` is accepted as an alias and stored as `date`. | An RFC 3339 string; read back in UTC. |
| `integer` | A whole number within ±(2^53 − 1), the range a JSON reader keeps exactly. | A JSON number. `3.0` is accepted, `3.5` is refused. |
| `decimal` | An exact decimal: at most 38 significant digits, and at most 38 digits on either side of the point. | Send a string (`"12.50"`) or a number; read back as its canonical string (`"12.5"`), so no digit is lost to a float. |
| `dateOnly` | A calendar day with no time and no time zone. | `"YYYY-MM-DD"`, sent and read as written. |
| `options` | One of the column's allowed values. | A JSON string that matches an allowed value exactly. |
| `json` | Any JSON document: an object, a list, a string, a number, `true`, `false`. | The document itself. |
| `reference` | The id of a row in another data table of the same workspace (or of the same table). | A JSON number, the row id. |
| `file` | One uploaded file per row, kept in the server's binary storage. | Read as the file's metadata; set only by uploading to the cell. See [File columns](#file-columns). |

`date` keeps the meaning it has always had: an instant. A column that holds
birthdays, due dates or other days that must not move with a time zone is a
`dateOnly` column. Existing columns keep their types; nothing is converted
when a server is upgraded.

### Filtering and sorting by type

Every type takes `eq`, `neq`, `isEmpty` and `isNotEmpty`. The range
conditions (`gt`, `gte`, `lt`, `lte`) and sorting compare numbers as numbers,
decimals as numbers (exactly on PostgreSQL), dates and days in time order,
and text in the database's text order. A `json` column cannot be compared by
order or sorted on: a document has no order a person would expect. `like` and
`ilike` match a `json` column's canonical text and an `options` column's
value; an `integer`, `decimal`, `dateOnly` or `reference` column refuses them,
naming the column, because PostgreSQL does not pattern-match those types.
A `file` column takes only `isEmpty` and `isNotEmpty`, and cannot be sorted
on.

## Which field fills which column

A Data table node that inserts, updates or upserts maps automatically by
default: each incoming field goes into the column of the same name. A name that
differs only in case, spaces, underscores and hyphens counts as the same, so a
form's "Full name" fills `full_name` and "E-mail" fills `email`.

- An exact name comes first. With both `email` and `Email` coming in, the
  column `email` takes `email`.
- A near match is made only when it is the one possible one. Two fields that
  could fill the same column, or one field that could fill two, are left out:
  map those manually.
- A field with no column is left out, and a column with no field keeps its
  default, or its value on an update.

Once the incoming fields are known, from the last run or from the form in front
of it, the node's panel says which columns are filled and which get nothing.
When no incoming field matches any column the step fails and names the fields,
instead of saving an empty row. When some match, the run succeeds and says
which fields it did not save. Only the Data table node matches near names: a database
or spreadsheet node takes exact ones.

## File columns

A `file` column holds one file per row: an invoice, a scan, a photo. The
bytes live in the server's binary storage, in a directory of the tenant's
own that no workflow execution can reach and that execution pruning never
touches; the row holds the file's metadata:

```json
{ "id": "file_…", "name": "invoice-0042.pdf", "size": 48213, "mimeType": "application/pdf", "sha256": "9f2c…" }
```

Every read of a row (the API, the Data table node, the agent tool, an
export) returns that metadata, never the bytes. A cell is empty (`null`)
until a file is uploaded to it.

**It needs binary storage.** Adding a file column, or creating a table with
one, is refused with 422 on a server without `binary.root`
(`KILASFLOW_BINARY_ROOT`), and the error names that setting. Uploads and
downloads on such a server answer 503.

**Uploading.** `PUT /datastores/{id}/rows/{rowId}/files/{column}` takes the
file's bytes as the request body and its name as `?name=`, and answers the
row. It replaces any file the cell held, and deletes the old one once the
new one is in place; a failed upload leaves the cell and its old file as
they were. `DELETE` on the same path empties the cell and deletes the file.
Both need `datastore:write`. A row write (insert, update, upsert, import)
cannot set a file cell: it is refused with 422, naming the column.

**Downloading.** `GET` on the same path streams the file. It needs
`datastore:read`. The answer is always an attachment
(`Content-Disposition: attachment`, with the name as RFC 6266 `filename*`
and an ASCII fallback), carries `X-Content-Type-Options: nosniff` and a
sandboxing content policy, and serves anything a browser could run (HTML,
SVG, XML, JavaScript) as `application/octet-stream`, so a file can never
run in the server's origin. `X-File-SHA256` carries the file's digest.

**Size and type.** One file is at most `datastore.max_file_bytes`
(`KILASFLOW_DATASTORE_MAX_FILE_BYTES`, 10 MiB by default), and never more
than `binary.max_bytes`; a larger file is refused with 413. The file's type
is read from its bytes, not taken from the client: a file sent as
`image/png` that is HTML is HTML. The client's `Content-Type` is used only
where the bytes cannot tell, such as a CSV or a `.docx`. A column can
restrict the types it takes with `accept`, a list of media types or
`type/*` ranges (at most 50):

```json
{ "name": "invoice", "type": "file", "accept": ["application/pdf", "image/*"] }
```

A file of another type is refused with 415. A range never admits HTML, SVG,
XML or script; to take one, name it. A file column takes no `default`,
`unique` or `required`.

**Deleting.** A file goes with whatever held it: deleting its row (singly,
by filter, or with a precondition), clearing the table, deleting the column,
deleting the table, replacing or clearing the cell, and purging the tenant.
The files are deleted once the database change has committed, so a change
that rolls back keeps them.

**Embedded editors.** A datastore session reaches the files of its own
table only, with the scopes above: `datastore:read` downloads,
`datastore:write` uploads and clears. Another table's file is answered 404.
The embedded grid shows the same split: a read-only session sees each file's
name and size and can download it, and only a session with
`datastore:write` gets the upload and remove buttons.

**In the grid.** A file cell shows the file's name and size; clicking it
downloads the file. Upload replaces the cell's file and the remove button
empties it. The Add row dialog leaves file columns out (upload once the row
exists), the filter bar offers them only `is empty` and `is not empty`, and
the search box never searches them.

**In workflows.** The Data table node and the agent tool read a file cell's
metadata like any other value, and filter it with the `isEmpty` and
`isNotEmpty` conditions; they do not map a value into it, so a file column is read-only to
them. Reading a cell's bytes into an item's binary data, or writing an
item's binary data into a cell, is not supported yet: upload and download
through the API.

## Querying

One filter model serves every surface. A filter is
`{type, filters, groups}`: `type` is `and` or `or`, `filters` is a list of
`{columnName, condition, value}` conditions, and `groups` holds nested
filters of the same shape, each joined to the conditions beside it by its
parent's `type`. "Status is open and (tier is pro or seats over 10)" is one
condition and one group:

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

A filter nests at most 4 levels deep, counting the top, and holds at most 100
conditions across every level. A group with no conditions is refused rather
than read as "every row", and so is a write whose filter holds no condition
at any level.

| Surface | Where the filter goes |
| --- | --- |
| HTTP API | The `filter` query parameter (the filter as JSON) on listing and counting rows; the `filter` body field on update, upsert, increment and delete. |
| Host SDK | `datastoreFilter(type, conditions, groups)` builds one; pass it to `listDatastoreRows`, `countDatastoreRows` or a row write. |
| Data table node | *Conditions* and *Must Match* are the top level; *Condition Groups* adds groups, each with its own *Must Match*, conditions and groups, up to the same 4 levels. |
| Data table agent tool | The model passes `match`, `conditions` and one level of `groups`, which compile into the same filter. One level keeps the schema free of recursive references, which several model providers refuse. A write tool's own conditions and groups are the author's, as on the node. |

On the node, a condition's column and operator and a group's *Must Match*
are written literally; only values take expressions. An item arriving from a
webhook supplies what a condition compares against, never which rows a
write addresses.

### Reading rows over the API

`GET /datastores/{id}/rows` takes these query parameters, all optional:

| Parameter | Meaning |
| --- | --- |
| `filter` | The filter as JSON, as above. |
| `columnName`, `condition`, `value`, `match` | The short form for flat conditions: repeat the first three together, once per condition, with `value=null` for the two that take none. `match` is `Any Condition`, the default, or `All Conditions`. Not together with `filter`. |
| `sort` | `column`, `column:asc` or `column:desc`, repeated for more keys, at most 5. Rows that tie come in id order. An empty cell comes first ascending and last descending. |
| `select` | A column to return, repeated, at most 100. `id`, `createdAt` and `updatedAt` always come back. |
| `limit`, `cursor` | The page size, at most 100, and the `nextCursor` of the page before. A cursor belongs to the sort it was made with. |

```bash
curl -G "$KILASFLOW_HOST/api/v1/datastores/$ID/rows" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  --data-urlencode 'filter={"type": "and", "filters": [{"columnName": "status", "condition": "eq", "value": "open"}]}' \
  -d sort=total:desc -d select=email -d select=total
```

`GET /datastores/{id}/rows/count` takes the same filter and answers with the number
of rows. The conditions are `eq`, `neq`, `gt`, `gte`, `lt`, `lte`, `like`, `ilike`,
`isEmpty` and `isNotEmpty`; the last two take no value in a filter.

### Exporting to n8n

n8n's Data table node takes one flat list of conditions. A filter with groups
exports as that flat list when it has an exact flat equivalent: every group
joins the way its parent does, or holds a single condition. Otherwise the
export keeps the top-level conditions and reports a blocking issue on
`filterGroups`, because n8n would read or write other rows than the node
does. An *Order By* is reported too: the exporter does not write it.

## Constraints

A column's type and constraints are set when the column is created, with the
table or later through *Add column*. Its menu, beside its name, renames it, makes
it unique or allows repeated values again, and deletes it. The rest does not
change afterwards: add a new column and move the values across.

### Required

A required column must hold a value in every row:

- an insert must give it a value, unless the column has a default;
- no write may set it to `null`.

An empty string is a value. Adding a required column to a table that already
has rows needs a default, which fills the column in every existing row.

### Default

A default is the value an inserted row takes when it does not name the
column. It must fit the column type (an allowed value for an `options`
column). It applies only when the column is left out: an insert that sends
`null` stores `null`, and is refused if the column is required. A `reference`
column takes no default, because a row id is not known before the row exists.

### Options

An `options` column lists between 1 and 100 allowed values, each at most 255
bytes and none twice. A value outside the list is refused, naming the column
and the allowed values. The Data table node offers the list as a choice in its
column mapper.

### Unique

A unique column refuses a second row with the same non-empty value. Every
type can be unique except `boolean` (it holds only two values) and `json` (two
spellings of one document are not told apart). See
[Unique columns](/concepts/datastore-concurrency/#unique-columns).

### References

A `reference` column names the data table it points into, by id. It holds row
ids of that table, and the database enforces them with a foreign key, so a
reference never points at a row that does not exist:

- **Writing.** A row id the referenced table does not hold is refused with
  422, naming the column, the id and the referenced table. In a batch (an
  import), the refusal also names the row.
- **Deleting a referenced row.** What happens depends on whether the
  reference column is required:
  - an **optional** reference is emptied: the referencing row stays and its
    cell becomes `null`;
  - a **required** reference refuses the delete with 409, naming the
    referencing table and column, while any row still points at the row.
    The same holds for *Clear*.
- **Deleting a referenced table** is refused with 409, naming the reference
  columns that point into it, until those columns are deleted. A table's
  references to itself do not count.
- **Tenancy.** A reference reaches only tables of the same workspace. Naming
  another workspace's table is refused as an unknown table, never as a
  forbidden one.

Deleting a workspace's data ([tenant deletion](/operate/tenant-deletion/))
drops its tables together, references included.

## Refusals name the column and the row

A value that does not fit is refused before anything is written. A single-row
write answers 422, or 409 for a value that a unique column already holds, and
`detail` names the column. An import, in any format, answers `200` and reports every refused row with its line number, the
column and the reason, and writes nothing.

## CSV cells by type

A CSV import reads each cell by its column's type. An empty cell is `null`
for every type except `string`, which keeps the empty text; an empty cell in
a required column takes the default, or refuses the line when there is none.
A file whose header leaves out a required column with no default is refused
as a whole.

| Type | A cell holds |
| --- | --- |
| `integer` | Digits with an optional sign: `42`, `-3`. |
| `decimal` | A decimal number: `12.50`, `-0.001`, `1e3`. |
| `dateOnly` | `YYYY-MM-DD`. |
| `options` | One allowed value, matched exactly after trimming spaces. |
| `json` | The document's JSON text: `{"a":1}`, `[1,2]`, `"text"`, `3`. A bare word that is not JSON (`text`) is refused. |
| `reference` | A row id: `7`. |
| `file` | Nothing: a file cell must be empty. A file cannot be imported; upload it to its row afterwards. |

An export writes each value in the spelling the import reads back, so an
exported file re-imports to the same values: a `json` cell holds the
document's canonical JSON text, a decimal its canonical digits. A `file`
cell exports as its metadata's JSON text, which an import refuses: the
export records which file a row held, and the file is uploaded again.

## Importing rows

`POST /datastores/{id}/rows/import` reads three formats, picked by
`Content-Type`:

| `Content-Type` | The body |
| --- | --- |
| `text/csv` (or none) | A header row naming user columns, then one record per line. |
| `application/json` | An array of row objects: `[{"email": "ada@example.com", "visits": 3}, ...]`. |
| `application/x-ndjson` | One row object per line. A blank line is skipped. |

Whatever the format, the rules are the same. Every row is validated before
any is written, the rows are written in one transaction, and a file with one
refused row writes nothing. The report lists each refused row with the line
it starts on, the column and the reason. The row ceiling of the table,
including a tenant plan's own ceiling, applies to the whole file: a file
holding more records than that ceiling is refused with `422` while it is
read, before anything is queued, since no import of it could succeed.

A JSON row names its own columns, matched without regard to case, so what a
CSV header refuses for the whole file is refused for the row that does it:
an unknown column, a system column (`id`, `createdAt`, `updatedAt`), or a
required column left out with no default. Values arrive as their own JSON
types and are not converted: a `string` column needs a JSON string, a
`number` column a JSON number, a `boolean` column `true` or `false`. A
`decimal` keeps every digit of its JSON number, and an `integer` is read as
an integer. A `json` column takes any JSON value. `null` is no value.

### Keeping an external id

To migrate rows from another system, keep its id in a unique column and
import with `upsertOn` naming that column. Each row then updates the row that
holds its value, or is inserted when none does, so the import can be run
again safely. Every row needs a value in that column, and a file may name
each value once.

### Large files

A synchronous import takes a body of at most 5 MiB. Add `async=true` to send
up to 16 MiB: the request checks that the body can be read, then answers
`202` with an import job, and the rows are validated and written in the
background.

```bash
curl -X POST "$KILASFLOW_HOST/api/v1/datastores/$ID/rows/import?async=true&upsertOn=externalId" \
  -H "Authorization: Bearer $KILASFLOW_API_KEY" \
  -H "Content-Type: application/x-ndjson" \
  --data-binary @contacts.ndjson
```

`GET /datastores/{id}/rows/import/{jobId}` reads the job:

| Field | Meaning |
| --- | --- |
| `state` | `queued` or `running` while it is pending; `succeeded` once every row is written; `failed` when none was. |
| `records` | The rows the file holds, refused ones included. |
| `inserted`, `updated`, `skipped` | The counts a synchronous import reports. |
| `failed` | The refused rows, each with its line, column and reason, as a synchronous import reports them. |
| `error` | Why a failed job wrote nothing. |

A job whose server stopped before it finished reads `failed`, with a reason
that says so; nothing from it was written, and the file can be sent again.
Finished jobs are kept for 7 days. A tenant may have 3 imports pending at
once, and one server holds at most 8 pending imports across every tenant,
because each holds its file in memory until it ends; past either bound the
next is refused with `429` until one ends.

An embed session or scoped key needs `datastore:write` to import, and the
same scope to read a job: the job reports the values it refused. A session
reads only its own table's jobs; any other reads as not found. A reference
refusal an embed session sees names the column and the row id but not the
referenced table, which the session is not told about.
