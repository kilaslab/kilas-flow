---
id: BUG-bad9zo
title: 'Outlook and Excel: numbers in lists, guest mailboxes, whole rows, n8n 2.2'
status: done
priority: medium
labels:
    - nodes
    - n8n
created: "2027-01-02T06:00:00Z"
updated: "2027-01-02T08:00:00Z"
---

# Description

Found by testing both nodes against the requests that Microsoft Graph documents:

- An expression that gives a number was read as an empty list. Updating a message with the category `{{ 2026 }}` took its categories away, and Excel's **Get rows** kept every column instead of the one named.
- A credential refused a shared mailbox with `#EXT#` in its name, which a guest account has. Graph takes it with `%23`.
- Reading whole rows of a sheet, such as `2:9`, failed without saying what to write. Graph sends no cells for a range without an end.
- An Outlook node imported from n8n at version 2.2 was exported at 2.1.

# Acceptance Criteria
- [x] `TestOutlookWritesTheMessageGraphDocuments`, `TestExcelReadsATablePastItsFirstPage`
- [x] `TestOutlookSharedMailboxNames`
- [x] `TestExcelReadRowsOfWholeRowsSaysWhatToWrite`
- [x] `TestMicrosoftNodesKeepTheirN8NVersion`

# Related Files
nodes/microsoft_outlook_exec.go, nodes/microsoft_excel_exec.go, internal/interop/n8n/n8n.go
