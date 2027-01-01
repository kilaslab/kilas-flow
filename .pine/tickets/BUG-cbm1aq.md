---
id: BUG-cbm1aq
title: A cut answer counts as whole in the Vector Store Tool and the Summarization Chain
status: done
priority: medium
created: "2027-01-01T18:23:24Z"
updated: "2027-01-01T18:23:25Z"
---

# Description

A model answer that reached its token limit is passed on as complete in two places: the answer a Vector Store Tool gives an AI Agent, and the partial summaries of a Summarization Chain (refine and map-reduce), whose finishReason is that of the last call only.

# Expected

The agent reads that the answer was cut. The summary's finishReason is `length` when any of its parts was cut.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestAgentVectorStoreAnswerToolTellsOfACutAnswer`, `TestSummarizationV2ReportsACutPartialSummary`

# Related Files
- nodes/vectorstore_tool.go
- nodes/ai_summarization.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `61a4bf15` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `61a4bf15` — fix(nodes): tell of a cut answer in the Vector Store Tool and summaries
