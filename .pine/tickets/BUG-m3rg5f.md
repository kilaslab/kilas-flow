---
id: BUG-m3rg5f
title: Merge counts the files of the items it makes only at the end
status: done
priority: high
labels:
    - nodes
    - memory
created: "2026-12-27T07:55:00Z"
updated: "2026-12-27T08:05:00Z"
---

# Description

Every item that Merge made of two got a list of files of its own, which the step did not count while it made them. A run with many pairs took more than twice the memory it asked for.

# Acceptance Criteria
- [x] A pair shares the list of the item that has all of its files: `TestMergeCombinesStreamsEveryWayItAdvertises`
- [x] A new list, and where a pair comes from, are counted as it is made: `TestWhatANodeMakesOfALittleIsCountedWhileItIsMade`

# Related Files
nodes/executors.go
