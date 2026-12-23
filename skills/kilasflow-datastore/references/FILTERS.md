# Filter grammar

A filter is what says which rows a read, update, delete, upsert or increment
acts on. It is one grammar everywhere: the management API's read, the node's
conditions panel and the agent tool's reads all compile to it.

## The two shapes

The **service envelope** is what the API takes and what the node's panel
compiles to:

```json
{
  "type": "and",
  "filters": [
    { "columnName": "status", "condition": "eq", "value": "active" },
    { "columnName": "score", "condition": "gte", "value": 10 }
  ]
}
```

`type` is `and` or `or`; `and`/`all`/`all condition(s)`,
`or`/`any`/`any condition(s)` and the empty string are all accepted spellings,
anything else is a 422 naming the two.

The **node panel** stores one row per condition, verbatim from the editor:
`filters.conditions[i].keyName` (the column), `.condition` (default `eq`) and
`.keyValue` (the value), with `match` on the node naming Any condition (`any`)
or All conditions (`all`). `NodeConditionsToFilter` renames `keyName` to
`columnName` and `keyValue` to `value`, so the panel and the API are one
grammar.

## Nested groups

A level may also carry `groups`: more envelopes of the same shape, joined to
that level's `filters` by its `type`. `status = open AND (tier = pro OR
seats > 10)` is:

```json
{
  "type": "and",
  "filters": [{ "columnName": "status", "condition": "eq", "value": "open" }],
  "groups": [
    {
      "type": "or",
      "filters": [
        { "columnName": "tier", "condition": "eq", "value": "pro" },
        { "columnName": "seats", "condition": "gt", "value": 10 }
      ]
    }
  ]
}
```

- At most 4 levels deep and 100 conditions in all; past either is a 422.
- A group with no condition of its own and no non-empty group is a 422, never a
  clause that matches everything. A filter made only of empty groups is an
  empty filter, which every write refuses.
- Writes take it in the JSON body as before. A row listing or count takes it
  as the `filter` query parameter (the object as JSON), instead of the flat
  triples and never beside them. The SDK sends a `Filter` object there for you;
  `datastoreFilter(type, conditions, groups)` builds one.
- A filter with groups never takes the one-statement upsert paths (by `id` or
  by a unique column): those need exactly one condition and nothing else.
- The agent's Data table tool (a `get`) takes `groups` too, one level deep
  (each `{match, conditions}`) and at most 10, so its schema stays free of
  recursive references that some providers reject.
- The node's conditions panel stays flat for now.

## Operators

Ten, and an unrecognised one is an error naming the set — never a dropped
predicate that leaves a WHERE clause which still parses:

| `condition` | Means | Fragment |
| --- | --- | --- |
| `eq` | equals | `= ?` |
| `neq` | not equals | `<> ?` |
| `like` | contains, case-sensitive | `GLOB ?` on SQLite, `LIKE ?` on PostgreSQL |
| `ilike` | contains, case-insensitive | `LIKE ?` on SQLite, `ILIKE ?` on PostgreSQL |
| `gt` / `gte` | greater than / or equal | `> ?` / `>= ?` |
| `lt` / `lte` | less than / or equal | `< ?` / `<= ?` |
| `isEmpty` | null, or the empty string on text | no placeholder |
| `isNotEmpty` | the negation of `isEmpty` | no placeholder |

The LIKE pair is the one place a dialect shows: PostgreSQL's `LIKE` is
case-sensitive while SQLite's is insensitive for ASCII and has no `ILIKE`, so
`like` is the case-sensitive match on both — `%` becomes `*`, `_` becomes `?`
and every GLOB metacharacter in the literal is bracketed — and `ilike` is the
insensitive one on both. `LIKE ESCAPE` is not supported: a backslash is literal
text.

`isEmpty` is null plus, for a `string` column only, the empty string: a string
holding `""` reads empty in the grid, a number holding `0` does not.

## Values

Values never reach SQL as text: every one is bound as a `?` placeholder, so the
composed statement contains no byte of a supplied value.

- **A null value** is not a missing value. `eq` with a null value compiles to
  `IS NULL` and `neq` to `IS NOT NULL`; any other operator with a null value is
  a 422 naming the column.
- **A value is coerced to its column's type** the way a write coerces it, with
  two filter rules: a LIKE pattern must be a string, and the `id` system column
  binds as an integer rather than a float.
- **Over the query string** the value arrives untyped, so one that parses as
  JSON takes the parsed type — `3` is a number, `true` a boolean — and anything
  else stays the string you wrote, which is what a LIKE pattern always is.
- **Inside a node**, `keyValue` supports expressions — `$json.email` binds per
  item — while `keyName` and the increment's `counterColumn` never do: a column
  name is resolved against the catalogue, not taken from an item. The same holds
  for a condition's operator and for a whole condition row written as one
  expression: the node, not the item, decides which column is compared and how.

## Columns you may filter on

A name is resolved against the datastore's live columns plus the three system
columns the editor offers: `id`, `createdAt`, `updatedAt`. Matching is
case-insensitive and the catalogue's spelling is what gets quoted, so
`createdat` and `createdAt` are one column on both drivers. A name that belongs to no column of *this* datastore is
rejected before any SQL text is built: quoting is the second line of defence,
never the first. `dryRunState` is reserved but not physical, so filtering on it
is the reserved-word error rather than unknown column. System columns are
readable and never writable.

## Match mode and emptiness

`match` defaults to `any` — n8n's Any Condition — which becomes `or`. The empty filter is not a wildcard:
`{"type":"and","filters":[]}` and an absent `filters` key decode to the same
thing, so a write carrying either is refused 422 with "an empty filter matches
nothing by refusal, never everything". A read is allowed to carry no filter; it
reads the page.

## On the command line

Every `kilasflow datastore rows` verb that takes a filter takes it the same two
ways. `--where column=value` is equality and repeats; all of them must match,
or any with `--match any`:

```
kilasflow datastore rows ds_01J8ZP --where status=active --where owner=ada
```

A value is read as JSON when it is JSON and as text otherwise, so a number held
in a string column is quoted: `--where 'code="123"'`. Any other operator is the
envelope itself, in `--filter`:

```
kilasflow datastore rows count ds_01J8ZP --filter '{"type":"and","filters":[
  {"columnName":"status","condition":"eq","value":"active"},
  {"columnName":"score","condition":"gte","value":10}]}'
```

`rows update`, `rows upsert`, `rows increment` and `rows delete` refuse to run
without one or the other. Over the API the same envelope is the `filter` object
of a write's JSON body.

## Paging

Row listings are keyset, not offset: `limit` defaults to 25 and clamps at 100,
and the `cursor` pins the last id seen, so a row inserted while you page lands
past every cursor you hold and cannot shift rows onto a page already read. A
cursor from another format is a 400, never a row offset. The CLI's
`--limit`/`--cursor` are that pair; the node's `Return all` bypasses both by
design, and its `limitPerInputRow` (default 50) reads that many rows per item.

## The agent tool's filters

`kilasflow.datastoreTool` compiles the same ten operators but accepts none of
the surprises: its schema is closed over the frozen column list of the one table
it bound, a filter row is a column plus an operator plus a value, and the
vocabulary is `eq`, `neq`, `like`, `ilike`, `gt`, `gte`, `lt`, `lte`, `isEmpty`,
`isNotEmpty`. The schema is a hint to the model, so every column and operator is
re-checked before any statement is built, and a call naming anything else is
refused with the names it may use instead.
