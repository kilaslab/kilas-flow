---
name: kilasflow-datastore
description: Use when reading or writing a KilasFlow data table, listing datastores or their columns, filtering which rows a call acts on, or moving rows as CSV. Triggers on "datastore", "table", "columns", "rows", "filter", "CSV", "limits".
kilasflow_skills_version: 1
kilasflow_commands:
  - kilasflow context
  - kilasflow datastore list
  - kilasflow datastore get
  - kilasflow datastore rows
  - kilasflow datastore rows get
  - kilasflow datastore rows count
  - kilasflow datastore rows insert
  - kilasflow datastore rows update
  - kilasflow datastore rows upsert
  - kilasflow datastore rows increment
  - kilasflow datastore rows delete
  - kilasflow datastore rows import
  - kilasflow datastore rows import-status
  - kilasflow datastore export
  - kilasflow datastore create
  - kilasflow datastore rename
  - kilasflow datastore delete
  - kilasflow datastore clear
  - kilasflow datastore columns add
  - kilasflow datastore columns rename
  - kilasflow datastore columns drop
  - kilasflow datastore columns unique
  - kilasflow datastore endpoint-workflow
  - kilasflow datastore files upload
  - kilasflow datastore files download
  - kilasflow datastore files clear
  - kilasflow api
kilasflow_operations:
  - list-datastores
  - get-datastore
  - list-datastore-rows
  - get-datastore-row
  - count-datastore-rows
  - get-datastore-import
  - export-datastore-rows
  - import-datastore-rows
  - insert-datastore-row
  - update-datastore-rows
  - delete-datastore-rows
  - upsert-datastore-row
  - increment-datastore-rows
  - create-datastore
  - rename-datastore
  - delete-datastore
  - add-datastore-column
  - rename-datastore-column
  - set-datastore-column-unique
  - get-datastore-endpoint-workflow
  - upload-datastore-file
  - download-datastore-file
  - clear-datastore-file
  - delete-datastore-column
  - clear-datastore
kilasflow_nodes:
  - kilasflow.datastore
  - kilasflow.datastoreTool
kilasflow_expression_roots:
  - $json
kilasflow_not_shipped:
  - 'No pack-install or tenant-create verbs: pack install and tenant create have no verbs yet'
  - 'No storage substitution for the datastore: one database serves every tenant, and there is no interface a host implements'
---

## Non-negotiables

1. Read the schema before you write a row. `kilasflow datastore get <datastoreId>` (`get-datastore`) is the only thing that says which columns exist and what type each holds; a write naming anything else is refused, and nothing creates a column on your way in.
2. A row write is an ordinary verb and a schema change is a guarded one. `kilasflow datastore rows insert`, `update`, `upsert`, `increment` and `import` run as they are; `kilasflow datastore create`, `rename`, `delete`, `clear` and `columns add|rename|drop|unique`, and `kilasflow datastore rows delete` and `files clear`, refuse without `--yes` (exit 3, `confirmation_required`), and `--yes` is passed only on the user's explicit instruction. `kilasflow api <operation-id>` asks for the same confirmation when the operation is one of those.
3. Never send an empty filter to a write. An update, delete, upsert or increment with no condition is refused 422: an empty filter matches nothing by refusal, never the whole table, because one that compiled to no predicate would rewrite or delete every row and answer 200.
4. A counter is `increment-datastore-rows`, never read-then-write. A value you got from `get-datastore-row` and wrote back with `update-datastore-rows` is a lost update waiting for the second worker; the increment adds in one statement and returns the value its own statement produced.

## Strong defaults

- Open with `kilasflow context`: server, identity, workflows, datastores and node types in one read-only call.
- Start from the validated example: `kilasflow skills show kilasflow-datastore --reference EXAMPLE.md` has the `create-datastore` body, and a workflow that inserts with automatic column mapping and reads the row back with a filter.
- Enumerate tables with `kilasflow datastore list` (`list-datastores`, `--limit` 1-500 defaulting to 100 and `--cursor` from the previous page); then `kilasflow datastore get <datastoreId>` (`get-datastore`) for `id`, `name` and `columns[{name,type}]`, where a type is one of `string`, `number`, `integer`, `decimal`, `boolean`, `date`, `dateOnly`, `options`, `json`, `reference` or `file`.
- Read rows with `kilasflow datastore rows <datastoreId>` (`list-datastore-rows`, `--limit` defaulting to 25 and clamped at 100, `--cursor` to keep paging). Narrow it with `--where status=active` (repeatable, equality) or `--filter '<json>'` for any other operator, order it with `--sort column:desc` and cut its columns with `--select`; read references/FILTERS.md before writing a filter. `kilasflow datastore rows count` (`count-datastore-rows`) takes the same filter and answers with the number.
- Read one row back with `kilasflow datastore rows get <datastoreId> <rowId>` (`get-datastore-row`); a write answers with the rows it wrote, so this is for re-reading later, not for verifying the last call.
- Write one call at a time: `kilasflow datastore rows insert <datastoreId> --values '{"sku":"A-1"}'` (`insert-datastore-row`), `rows update --where sku=A-1 --values '{"qty":5}'` (`update-datastore-rows`, answers `matched` plus the rows), `kilasflow datastore rows upsert` with the same two flags (`upsert-datastore-row`, answers `inserted`, so you can see which branch ran), `kilasflow datastore rows increment <datastoreId> <column> --where … --amount 2` (`increment-datastore-rows`, a number column, 1 when you name no amount, an empty cell counting as zero) and `rows delete --where … --yes` (`delete-datastore-rows`, answers `deleted` plus the rows).
- Make a retried insert or upsert safe: `--idempotency-key <key>` on `rows insert` or `rows upsert` replays the first outcome with no second row and marks the response `Idempotent-Replayed: true`; the same key against a different request or resource is 409.
- Make a write conditional on a stamp a read returned: `--if-updated-at <updatedAt>` on `rows update` and `rows delete` turns it into compare-and-swap on that row's `updatedAt`, must match exactly one row, and answers 409 with the row's current stamp when it moved.
- Move rows as CSV: `kilasflow datastore export <datastoreId>` (`export-datastore-rows`) streams RFC 4180 CSV to stdout, `--out rows.csv` writes the file 0600 and reports `path` and `bytes`, and the API's `includeSystemColumns` adds `id`, `createdAt` and `updatedAt` for a backup rather than for a sheet somebody will edit.
- Import a file with `kilasflow datastore rows import <datastoreId> --file rows.csv` (`import-datastore-rows`): CSV, a JSON array of rows (`.json`) or one JSON row per line (`.ndjson`), told apart by the extension or `--format`, and every record is validated before any row is written. An import, keyed or not, is one transaction: if a row is refused while writing (a unique clash with a row written meanwhile, or the row ceiling), nothing from the file stays and the 422 names the line. Add `--upsert-on <column>` to key each row on a unique column the file carries: a row updates the row holding its value there or is inserted, so a re-run or a migration that keeps the old system's id never makes a second row (the report counts `updated` beside `inserted`). `--async` answers with a job at once and is required over 5 MiB; `kilasflow datastore rows import-status <datastoreId> <jobId>` (`get-datastore-import`) reads its state.
- Change the schema with the guarded verbs: `kilasflow datastore create <name> --yes` (`create-datastore`; the verb takes only the name, so add columns afterwards or send `name` and `columns[{name,type}]` in one call with `kilasflow api create-datastore --body @table.json`), `kilasflow datastore rename <datastoreId> <newName> --yes` (`rename-datastore`), `kilasflow datastore columns add <datastoreId> <name> --type <type> --yes` (`add-datastore-column`), `kilasflow datastore columns rename <datastoreId> <name> <newName> --yes` (`rename-datastore-column`), `kilasflow datastore columns drop <datastoreId> <name> --yes` (`delete-datastore-column`, which also drops the values), `kilasflow datastore clear <datastoreId> --yes` (`clear-datastore`, removes every row and keeps the schema) and `kilasflow datastore delete <datastoreId> --yes` (`delete-datastore`, 204). A column name is 1-63 bytes matching `^[a-zA-Z][a-zA-Z0-9_]*$`, and `id`, `createdAt`, `updatedAt` and `dryRunState` are reserved case-insensitively.
- Say what a new column is when you add it: `kilasflow datastore columns add` takes `--unique`, `--required`, `--default <json>`, `--option <value>` for an `options` column, `--references <datastoreId>` for a `reference` one and `--accept <type>` for a `file` one. `kilasflow datastore columns unique <datastoreId> <name> --unique true --yes` (`set-datastore-column-unique`) changes the rule later, and answers 409 when the rows already repeat a value.
- A `file` cell is written and read on its own: `kilasflow datastore files upload <datastoreId> <rowId> <column> --from <path>` (`upload-datastore-file`, or `--text` / `--base64` when there is no path to name), `kilasflow datastore files download <datastoreId> <rowId> <column> --out <path>` (`download-datastore-file`) and `kilasflow datastore files clear <datastoreId> <rowId> <column> --yes` (`clear-datastore-file`).
- Serve a table as a REST API without drawing it: `kilasflow datastore endpoint-workflow <datastoreId>` (`get-datastore-endpoint-workflow`) answers a workflow document under `data.document` and saves nothing; create it, read it, and activate it only when the user asks.
- Inside a workflow use the node rather than the API: `kilasflow.datastore` carries the row operations `insert`, `get`, `update`, `upsert`, `increment`, `delete`, `ifExists` and `ifNotExists` and the table operations `create`, `list`, `rename`, `deleteTable` and `clear`. Its `dataTableId` locator resolves By-ID or By-Name in the tenant's own catalogue, `columns` is the resource mapper (`Values to Send`, automatic mapping intersects the item's keys with the live schema), `match` is Any/All Conditions, and `filters.conditions[i]` is the `keyName`/`condition`/`keyValue` triple. Only the value slots are expression-capable (`keyValue` supports `$json`, and so does a mapped value); `keyName` and `counterColumn` are column names and never expressions, a condition's operator is never one either, and neither is a whole condition row, so an incoming item supplies only the value it compares.
- `kilasflow.datastoreTool` is the agent tool: it binds one table and performs one of `get` (the default), `insert`, `update`, `upsert` or `delete`. A `get` freezes that table's columns into a closed schema, answers filtered reads from the fixed ten-operator vocabulary (with up to 10 one-level `groups` for mixed and/or questions), and caps a call at 50 rows by default, 200 rows and 256 KiB. A write takes its values from the `$fromAI` calls in its parameters, which are its whole schema, runs through the node's own write rules (a matching write needs a condition, and only a mapped column's value or a condition's `keyValue` may be an expression or call `$fromAI`: the write's structure is written literally), hands the model's values to an expression as data it computes with and never as code it runs (a `$fromAI` key must be declared one way everywhere), and answers `operation`, `affected` and the rows. An `insert` that maps no column reads instead, which is what keeps tools built before writes existed reading; an `update` or `upsert` that maps none is refused.
- On a write tool the author's operator is final and the model fills only the value it compares, so `neq`, `like`, `ilike`, `gt`, `gte`, `lt` or `lte` against a model-filled `keyValue` can still match many rows (`delete` where `id` `neq` the model's value deletes every row but one, and a `%` under `like` matches them all): use `eq` on a column that names one row when a write is meant to touch one.
- Plan against the bounds, which refuse a write and never evict a row: 100 datastores per tenant, 100 columns per datastore, 100,000 rows per datastore and 1 MiB per value.

## Decision tree

```
what are you doing?
|
+-- discovering
|     -> kilasflow datastore list
|        then kilasflow datastore get <datastoreId> for the columns
|
+-- reading rows
|     -> kilasflow datastore rows <datastoreId> --limit 50 --cursor <cursor>
|        with a filter: --where status=active, or --filter '<json>' for any other operator
|        the grammar is references/FILTERS.md
|
+-- writing rows
|     -> kilasflow datastore rows insert <datastoreId> --values @row.json
|        kilasflow datastore rows update / upsert / increment / delete
|        update/delete: the filter is mandatory and non-empty
|        increment for a counter, upsert for create-or-update
|
+-- a bulk load
|     -> kilasflow datastore rows import <datastoreId> --file rows.csv
|        one bad record imports nothing and names its line
|
+-- a spreadsheet out
|     -> kilasflow datastore export <datastoreId> > rows.csv
|
+-- changing the schema
|     -> kilasflow datastore create / rename / clear / delete
|        kilasflow datastore columns add / rename / drop
|        all guarded: they refuse without --yes, so ask the user first
|
+-- refused 409 on a conditional write
|     -> the row moved after you read it: re-read, re-apply against the new stamp
|
+-- refused 422
      -> a name, a type, a filter or a limit the store will not take:
         the message names what to change, and references/FILTERS.md has the filter cases
```

## Not shipped yet

- No pack-install or tenant-create verbs: pack install and tenant create have no verbs yet. Tenant create is served, so reach it with `kilasflow api <operation-id>` and `--path`/`--body` until a verb exists for it; pack install has no operation at all. Credential, schedule, datastore and tenant deletes do have guarded verbs that take `--yes`.
- No storage substitution for the datastore: one database serves every tenant, and there is no interface a host implements. Size the server's database for the tables the tenant writes, and treat a datastore as tenant data that lives in that database rather than in a store the host supplies.

## Anti-patterns

- "I remember the columns" → the write is refused, or worse it writes the columns that did exist and drops the rest of your intent → `kilasflow datastore get <datastoreId>` first and build the `values` object from what it returned.
- "I'll just update the counter I read" → two workers read the same value and the second write erases the first → `increment-datastore-rows` with the same filter, which adds in one statement and answers the value its own statement produced.
- "Delete with an empty filter to clear it" → refused 422 by design, because the version that matched everything would empty a table on a 200 → `clear-datastore` to remove every row deliberately, or a filter with at least one condition.
- "The upsert matched on `email`, so two workers cannot both insert" → only an upsert addressed by `id`, or by one `eq` on a column marked unique, is a single statement; any other column is read-then-write with no shared transaction → mark the key column unique (`set-datastore-column-unique`), give the row its own id, or accept that a loser of the race needs to be reconciled.
- "CSV import returned a body, so the rows landed" → a file with one failed record writes nothing and reports each failure by line → read `inserted`, `skipped` and `failed[]`, fix the named lines and send the file again.
- "It exported to stdout, so the CSV is safe" → a cell a spreadsheet would evaluate is prefixed with a quote on export and unquoted on import, and the file lands 0600 only when you pass `--out` → use `--out <path>` for anything kept, and never open a tenant's export in a sheet you trust.
- "One big `datastore rows` call will read it all" → the page is 25 rows by default and clamps at 100, so the rest is silently absent → follow `--cursor` until it is empty, or `export-datastore-rows` when the whole table is what you want.
- "I'll raise the limit for a bigger read" → the row listing clamps, and the datastore's own caps refuse a huge write rather than evicting rows → page with the cursor, and read the refusal's numbers instead of retrying.

## Reference files

| File | Read when |
| --- | --- |
| EXAMPLE.md | you are creating a table or pointing a workflow at one and need the create body, the locator, the column mapper and a filter written out |
| FILTERS.md | you are writing a filter for a read, update, delete, upsert or increment, or you need the operator list, value coercion, match mode or paging rules |
