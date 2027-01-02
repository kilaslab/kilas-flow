---
id: BUG-smr0tn
title: Errors of many steps name the wrong item or none
status: done
priority: medium
created: "2027-01-01T17:39:25Z"
updated: "2027-01-01T17:39:26Z"
---

# Description

An error that stops a step has to say which of its items it is about. Three ways it did not:

1. Google Sheets, Airtable and Execution Data counted the items from 0, all other steps from 1. In Google Sheets a run over several sheets counted among the items of one sheet.
2. Airtable left the number out when it got a single item, which is how a step that goes on after an error gets all of them.
3. Gmail, Google Drive, Calendar, Docs and Tasks, Slack, Discord, Notion, Supabase, GitHub, Microsoft Excel and Outlook, WhatsApp, WordPress, the packs (Telegram, WAHA), Redis, Send Email and RSS named no item at all. Nor did Edit Fields, and an expression that failed in most other steps.

# Expected

Every one of them names the item by its place in the step's whole input, counted from 1. A run of a single item that stops needs no number.

# Acceptance Criteria
- [x] `TestAStepNamesTheItemThatStoppedIt` fails before the fix and passes after it
- [x] Google Sheets: `TestSheetsNamesTheItemThatCannotBeWritten`; Airtable: `TestAirtableAPartlyRefusedBatchFailsOnlyTheItemAtFault`
- [x] A packed step: `internal/routing` tests pass

# Related Files
- internal/engine/item_error.go
- internal/routing/executor.go
- nodes/chatops.go
- nodes/google_workspace.go
- nodes/google_sheets_exec.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `562d2ad3` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `562d2ad3` — fix(nodes): an error names the item that it is about
- Files changed (base → working tree):

```
 nodes/airtable_exec.go          | 215 +++++++++++++++++++++++++++-------------
 nodes/airtable_matching_test.go |  25 +++++
 nodes/airtable_test.go          |  39 +++++++-
 3 files changed, 210 insertions(+), 69 deletions(-)
```
