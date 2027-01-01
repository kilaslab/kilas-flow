---
id: BUG-wfvr95
title: Airtable writes every item to the first item's table and merges items without a key
status: done
priority: medium
created: "2027-01-01T17:39:26Z"
updated: "2027-01-01T17:39:27Z"
---

# Description

Airtable, several items in one run:

1. Base and Table were read from the first item. With `{{ $json.table }}` every record went to the first item's table.
2. Create or Update with no value in the matching column: Airtable merges by what it holds, so every such item was written over the one record without a value, or added one.
3. Create or Update with the same new value twice in a batch of ten made two records.
4. Errors counted the items from 0, and left the number out for a single item.

# Expected

1. Each item goes to the table that it names. One that names none goes where the first one does, as in Google Sheets.
2. The item fails and names the column.
3. The second item updates the record that the first one made.
4. Items are counted from 1, always.

# Acceptance Criteria
- [x] `TestAirtableWritesEachItemToTheTableItNames`, `TestAirtableUpsertKeepsOneRecordForAValue` fail before the fix and pass after it
- [x] `TestAirtableAPartlyRefusedBatchFailsOnlyTheItemAtFault` names the fourth item

# Related Files
- nodes/airtable_exec.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6b0c8d70` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `6b0c8d70` — fix(nodes): Airtable writes each item to its table and its record
