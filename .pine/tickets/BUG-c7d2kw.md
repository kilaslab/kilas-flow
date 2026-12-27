---
id: BUG-c7d2kw
title: Compare Datasets counts its Different items only at the end
status: done
priority: high
labels:
    - nodes
    - memory
created: "2026-12-27T08:20:00Z"
updated: "2026-12-27T08:30:00Z"
---

# Description

Every item of the Different output has an object of its own for each field that differs, so the output takes about twice the memory of the two inputs. The step did not count it while it made it.

# Acceptance Criteria
- [x] An item of Different is counted as it is made: `TestWhatANodeMakesOfALittleIsCountedWhileItIsMade`

# Related Files
nodes/data_utility.go
