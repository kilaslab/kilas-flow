---
id: BUG-ey6t4t
title: The import reports expressions in embeddings and splitters that now work
status: done
priority: medium
created: "2027-01-01T18:00:36Z"
updated: "2027-01-01T18:00:37Z"
---

# Description

After the embeddings nodes and the text splitters learned to read expressions, an n8n import still reports each of their expressions as one the node does not evaluate, and blocks on it.

# Expected

No entry about an expression that works.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestTheNodesReadAsWrittenEvaluateNothing`, `TestTheEmbeddingsProvidersImportExportAndImportAgainUnchanged`

# Related Files
- internal/interop/n8n/lost_expressions.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `ba33ce62` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `b6d00f95` — fix(interop): expressions in embeddings and splitters import as ones that work
- Files changed (base → working tree):

```
 .../interop/n8n/embeddings_providers_import_test.go    | 18 ++++--------------
 internal/interop/n8n/lost_expressions.go               |  4 ----
 internal/interop/n8n/lost_expressions_test.go          | 18 +++++++-----------
 3 files changed, 11 insertions(+), 29 deletions(-)
```
