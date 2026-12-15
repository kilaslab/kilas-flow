---
title: Data tables
description: The column types a data table holds, the required, default, options and reference constraints, and how each type reads from a CSV file.
---

A data table (a *datastore* in the API) is a table your workflows and your
backend share: the Data table node, the data table agent tool, the HTTP API
and the host SDK all read and write the same rows. This page covers what a
column can hold and the rules it can enforce. For what a table guarantees
under concurrent writers, see
[Datastore concurrency](/concepts/datastore-concurrency/); for every
endpoint, see the [datastores reference](/reference/api/datastores/).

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
`ilike` match a `json` column's canonical text.

## Constraints

A column's type and constraints are set when the column is created, with the
table or later through *Add column*. They do not change afterwards, like the
type; to change one, add a new column and move the values across.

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
write answers 422 with the column in the error's location (`body.<column>`).
A CSV import reports every refused line with its line number, the column and
the reason, and writes nothing.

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

An export writes each value in the spelling the import reads back, so an
exported file re-imports to the same values: a `json` cell holds the
document's canonical JSON text, a decimal its canonical digits.
