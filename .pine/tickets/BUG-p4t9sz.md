---
id: BUG-p4t9sz
title: A regular expression of a workflow has a size
status: done
priority: high
labels:
    - expressions
    - conditions
created: "2026-12-27T01:30:00Z"
updated: "2026-12-27T01:30:00Z"
---

# Description

A pattern with counts is short to write and large to run. match() bounded the parts of a pattern and not what its groups take while it runs, and the regex conditions of If, Filter, Switch, the Model Selector and trigger filters, and the pattern of an output schema, bounded nothing. Conditions also compiled the pattern again for every item.

# Acceptance Criteria
- [x] The groups of a pattern in match() count against the memory of an expression: `TestAnExpressionStopsAtItsLimits`
- [x] A condition's pattern has a size, long lists of words and ordinary classes keep working, and the message stays short: `TestAPatternHasASize`

# Related Files
internal/expression/pattern.go, internal/conditions/conditions.go, internal/ai/outputschema.go
