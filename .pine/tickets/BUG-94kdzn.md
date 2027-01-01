---
id: BUG-94kdzn
title: The data loader ignores expressions in its field names
status: done
priority: medium
created: "2027-01-01T18:13:37Z"
updated: "2027-01-01T18:13:38Z"
---

# Description

On the Default Data Loader, an expression in Text field or Metadata field is not read. The loader falls back to another field that usually holds text, so the wrong text can be embedded, and the metadata is left out without a word.

# Expected

The expression gives the field's name for each item. One that gives nothing fails the item.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestDocumentLoaderReadsExpressionsInItsFieldNames`

# Related Files
- nodes/rag.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `06a71052` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `06a71052` — fix(nodes): the data loader reads expressions in its field names
