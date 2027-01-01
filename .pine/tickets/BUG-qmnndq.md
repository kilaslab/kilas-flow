---
id: BUG-qmnndq
title: Question and Answer Chain ignores an expression in Context field
status: done
priority: medium
created: "2027-01-01T18:09:52Z"
updated: "2027-01-01T18:09:53Z"
---

# Description

On the Question and Answer Chain, an expression in the Context field option is not read. The chain finds no such field, sends the question without the reference text, and the run succeeds with an answer from the model's own knowledge.

# Expected

The expression is read for each item. If it does not give the name of a field the item has, the item fails.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestChainRetrievalQaAnswersFromTheItemsReferenceText`

# Related Files
- nodes/ai_chains.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `e84c2ffd` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `e84c2ffd` — fix(nodes): the Q&A chain reads an expression in Context field
