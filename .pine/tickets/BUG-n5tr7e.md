---
id: BUG-n5tr7e
title: 'Regular expressions and powers outside the happy path'
status: done
priority: low
labels:
    - engine
created: "2027-01-01T10:00:00Z"
updated: "2027-01-01T11:00:00Z"
---

# Description

A condition with a large pattern on a long text went on for half a minute, also when its run was cancelled or out of time. Two regex conditions in one node compiled both patterns again for each item. `8 ** (1/3)` in a Code node gave 1.9999999999999998, so rounding down gave 1 where Node.js gives 2.

# Acceptance Criteria
- [x] A long match ends with its run, in IF, Filter, Switch, Model Selector and trigger conditions: `TestALongMatchStopsWithItsRun`
- [x] Several patterns of a node stay compiled: `TestSeveralPatternsOfANodeAreKept`
- [x] The patterns of output schemas start over at 200
- [x] Powers with a fraction are at most one unit in the last place from Node.js 22 on 100,000 random pairs, before more than half differed: `TestPowersAreExact`. In an expression and the AI Calculator: `internal/jsmath`, with a test that holds it to the engine's copy

# Related Files
internal/expression/pattern.go
internal/conditions/conditions.go
third_party/goja/fdlibm_pow.go
internal/jsmath/pow.go
third_party/goja/PROVENANCE.md
