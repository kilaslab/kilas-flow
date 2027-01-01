---
id: BUG-h7t935
title: Text splitters ignore expressions in chunk size, overlap and separator
status: done
priority: medium
created: "2027-01-01T17:48:02Z"
updated: "2027-01-01T17:48:03Z"
---

# Description

The Recursive, Character and Token text splitters save expressions in Chunk size, Chunk overlap and Separator and never read them. The sizes silently become the defaults, and the separator becomes the stored JSON of the expression, so the document is not split on it.

# Expected

The expressions are read once, before the items arrive. One that gives nothing, or a size outside the range, fails the node and names the field.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestSplittersReadTheirExpressions`

# Related Files
- nodes/rag_splitters.go
- nodes/rag.go
- nodes/model_expressions.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `b4c17037` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `b4c17037` — fix(nodes): read expressions in the text splitters
