---
id: BUG-2kwfxs
title: Google Sheets Append or Update adds a new key twice when two items have it
status: done
priority: medium
created: "2027-01-01T17:39:27Z"
updated: "2027-01-01T17:39:28Z"
---

# Description

Google Sheets, Append or Update Row: every item was matched against the sheet as it was before the step. Two items with one new key added two rows. Each run after that changed the first of them and left the second as it was, so the sheet kept an outdated double.

Two more writes that nobody noticed: with automatic mapping an item without a value in the matching column is added as a new row on every run, and an Update that finds no row changes nothing.

# Expected

A later item with the same key goes into the row that the earlier one adds. The run names the items that were added for want of a key, and those that an Update found no row for.

# Acceptance Criteria
- [x] `TestSheetsAppendOrUpdateAddsOneRowForAKeyThatComesTwice` fails before the fix and passes after it. It takes the place of a test that kept the two rows
- [x] `TestSheetsAppendOrUpdateAutoMapAppendsAnItemWithoutTheKey` has the warnings

# Related Files
- nodes/google_sheets_write.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `92c85e32` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `92c85e32` — fix(nodes): Google Sheets adds one row for a key that comes twice
