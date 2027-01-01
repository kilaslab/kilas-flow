---
id: BUG-xn9czr
title: 'Bugs from the second AI and node QA round: routing, input fields, schemas, bounds, data table tool, vector ids, timeouts'
status: testing
priority: high
created: "2027-01-01T15:35:00Z"
updated: "2027-01-01T15:45:00Z"
---

# Description

A second QA round on a live server (four agents: input fields, schemas and bounds, routing and duplicates, tool parameters and timeouts) found bugs that gave wrong results in successful runs. All fixed here, each with a test that failed first.

Routing and engine
- If and Filter under continueRegularOutput passed an error item, without the item's fields, as a match. Now the If sends the item to false and the Filter drops it (node.Definition.FailedItemOutput).
- Timeouts said only "context deadline exceeded". The step's Timeout, the workflow's Timeout, the server's default and the server maximum are now named, with where to raise them; HTTP Request names its own timeout option.
- Switch saved settings it did not run (fallback 1 / "bogus", "true" as text, n8n options, expression mode).
- Under continue on error, a node run one item at a time named the third item "item 1" (Request.ItemOffset ignored).

AI nodes
- Summarization v1 each-item mode was whole-batch; v2 sent every string of an item when the named text was empty.
- chainInputText fell back to chatInput when a set expression resolved empty, and ignored a non-string chatInput.
- finishReason in the outputs of Agent, LLM Chain, Q&A, Summarization; Extractor/Classifier/Sentiment fail at once on a cut answer.
- Workflow Tool and $fromAI tools check declared types and required inputs (numbers and booleans for a text argument pass as text).
- Empty parser schema refused at save; agent empty-prompt error names the expression.

Schemas and bounds
- null in an example forced type null; $ref and unsatisfiable ranges refused in parser, Code Tool and endpoint schemas.
- Numeric options refused at save instead of silently replaced; model retries capped at 10.

Data
- Data table Tool update/upsert leaves unsent columns as they were; new atomic increment; upsert without a match value fails.
- Qdrant and Pinecone reuse the document id (also numeric or from loader metadata) so a re-run replaces.
- Own kilasflow.* export re-imports as the native node; an empty n8n Filter imports runnable.

# Acceptance Criteria
- [x] Failing test first for each fix, then passing
- [x] go test ./... passes except three failures that also fail on main: internal/engine TestSmallRunsGoBeforeOlderLargeOnes, internal/cli TestRootedFilesConfineEveryOperation, internal/nobody TestNobodyAnswersThere (macOS)
- [x] Docs regenerated, CHANGELOG updated
- [ ] Live re-run of the QA repros (Panggil balance was nearly exhausted; not run)

# Not fixed
- Data Table node NaN/Infinity from a Code node arrives as null (JSON.stringify in internal/jsrun).
- Agent structured-output repair loop in internal/ai/loop.go still retries a cut answer.
- Item numbering in vector store, pgvector, HTTP and Code node messages not yet offset; Google Sheets counts from 0.
