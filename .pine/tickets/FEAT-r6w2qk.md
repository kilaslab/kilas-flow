---
id: FEAT-r6w2qk
title: The node picker opens with the steps most workflows need
status: done
priority: medium
labels:
    - editor
    - ux
created: "2026-12-23T03:30:00Z"
updated: "2026-12-23T03:30:00Z"
---

# Description

The picker listed its categories by name, so it opened on AI: some sixty rows of chat models, embeddings and tools stood above HTTP Request, IF and Set. Searching for "http" or "google sheets" put the agent's tool above the step of that name.

# Acceptance Criteria
- [x] The list opens with Core, Flow, Transform and AI, with HTTP Request, IF and Set first
- [x] What only attaches to another step (models, memory, tools) has a group of its own at the end
- [x] A search lists an exact name first, and the step before the tool named after it
- [x] The list for an agent's slot is as it was

# Implementation Plan

# Notes

What counts as a part is read from the ports, not from a list of types.
