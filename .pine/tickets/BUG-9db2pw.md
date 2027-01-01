---
id: BUG-9db2pw
title: Editor stays 'Unsaved changes' after clearing a number field
status: testing
priority: medium
created: "2027-01-01T07:12:44Z"
updated: "2027-01-01T07:25:00Z"
---

# Description

Clearing a number field (for example Temperature on the OpenAI-Compatible Chat
Model) writes `undefined` into the node's parameters. JSON drops that key, so
the server stores and returns the document without it. The editor's dirty check
(`workflowDocumentEquals` → `sameJSON`) counted the `undefined` key as a
difference, so the draft never matched the saved document: every Save returned
200 with the same revision, and "Unsaved changes" stayed.

# Steps to Reproduce

1. Open a workflow, open a node with a number field.
2. Type a value in the field, clear it, close the panel.
3. Press Save any number of times.

# Expected

"All changes saved" after Save (or no dirty state at all, when the value ends
up as it was).

# Actual

"Unsaved changes" stays after every Save; only a page reload clears it.

# Acceptance Criteria
- [x] `sameJSON` and `stableJSON` treat a key holding `undefined` as absent, as JSON does
- [x] A test in the existing `workflowDocumentEquals` block covers it
- [x] In the app: type then clear → clean; set, save → clean; clear → dirty; save → clean

# Related Files

- web/src/lib/workflow-editor/document.ts
- web/src/lib/workflow-editor/canvas-projection.test.ts

# Attachments

Verified on a copy of the dev database, in the editor on Vite. Web suite: 194
files, 3514 tests pass; svelte-check: 0 errors.
