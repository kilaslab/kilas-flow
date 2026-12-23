---
id: FEAT-t4x8ns
title: 'Save what several database nodes do as a whole'
status: done
priority: high
labels:
    - engine
    - nodes
created: "2026-12-23T16:00:00Z"
updated: "2026-12-23T18:00:00Z"
---

# Description

Taking stock in one node and writing the order in the next could be made safe only by writing both into one SQL statement. A Database Transaction node runs the steps connected to it as one transaction in PostgreSQL, MySQL or SQLite.

# Acceptance Criteria
- [x] Nothing is saved when a step fails, takes too long, is cancelled, panics, wants to pause, or does not come back
- [x] What comes after the node runs only once the database has confirmed the commit
- [x] A step whose own On Error lets the run go on takes back only what it did itself, on all three databases
- [x] Twelve callers for five pieces sell five
- [x] A server that dies in a transaction leaves nothing of it behind, and the run that starts again saves it once
- [x] A pause, an answer to the caller, a nested transaction and a step reached from outside are refused before the workflow is saved as active
- [x] Trying one step in the editor saves nothing
