---
id: BUG-c8kd3v
title: A script that comes back from a wait keeps the slot beside its tenant's from others
status: done
priority: medium
labels:
    - engine
created: "2027-01-01T08:30:00Z"
updated: "2027-01-01T08:45:00Z"
---

# Description

A script that waited for memory goes first when it comes back. Where its tenant's scripts held all slots, it stood at the head of the line for the one slot beside them, which only a tenant with none at work may have. Until one of its tenant's scripts ended, no other tenant's script began.

# Acceptance Criteria
- [x] Another tenant's script begins while it waits, and a slot that comes free is still its own first: `TestAScriptThatComesBackLeavesTheSlotBesideToOthers`

# Related Files
internal/jsworker/memory.go
