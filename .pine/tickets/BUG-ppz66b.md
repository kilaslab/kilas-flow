---
id: BUG-ppz66b
title: An n8n import drops agent, classifier and sub-workflow settings in silence
status: done
priority: medium
created: "2027-01-01T17:46:49Z"
updated: "2027-01-01T17:46:50Z"
---

# Description
An n8n import left these out and its report said nothing:

1. Options of the AI Agent that it does not have, such as the token limit for what it reads from memory.
2. Batching of the Text Classifier and the Question and Answer Chain. The agent and the Sentiment Analysis node name theirs.
3. The fields of an Execute Sub-workflow Trigger that are given as a JSON example. The trigger took any data, so the calling node listed no fields and a model that calls the workflow as a tool was offered no arguments.

# Expected
1 and 2 are in the report. 3 comes in as the same fields, declared one by one.

# Acceptance Criteria
- [x] `TestImportReportsAgentBatchingAsDropped` has 1 and 2, and failed before
- [x] `TestASubWorkflowTriggerImportsAsARootThatCompiles` has 3, and failed before

# Related Files
- internal/interop/n8n/parameters.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `6694659e` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `6694659e` — fix(interop): name the agent and chain options an import leaves out
