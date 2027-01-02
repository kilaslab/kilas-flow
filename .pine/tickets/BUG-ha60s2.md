---
id: BUG-ha60s2
title: A classifier or extractor tells the model the word expression
status: done
priority: medium
created: "2027-01-01T18:03:23Z"
updated: "2027-01-01T18:03:24Z"
---

# Description

An expression in the name or the description of a Text Classifier category or an Information Extractor attribute saves and runs, and the model reads the word "expression" in its place. An extracted field is then called `expression`.

# Expected

The node is refused with the row and the field named. Categories and attributes are fixed values.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnActiveVersionKeepsASettingThatIsRefusedNow`, cases "classifier" and "extractor"

# Related Files
- nodes/ai_chains.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `d22f086c` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `d22f086c` — fix(nodes): refuse an expression in a category or an attribute
