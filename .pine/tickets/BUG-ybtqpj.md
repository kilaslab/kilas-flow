---
id: BUG-ybtqpj
title: Embeddings nodes send an expression as it is stored
status: done
priority: medium
created: "2027-01-01T17:43:50Z"
updated: "2027-01-01T17:43:52Z"
---

# Description

The embeddings nodes (Embeddings, Azure OpenAI, Cohere, Mistral, Hugging Face, Bedrock, Vertex AI) save expressions in their fields and never read them: the model is sent as the stored `{"mode":"expression",...}`, Dimensions, Batch size and Base URL fail the run, and Timeout falls back to 60 seconds.

# Expected

An expression such as `{{ $vars.embeddingsModel }}` is read. As a step the node can read the first item. Connected to a vector store it runs before the items do, so `$json` gives nothing there and the error says why.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestEmbeddingsReadTheirExpressions`

# Related Files
- nodes/embeddings_native.go
- nodes/pgvector.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `3181ccb0` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `3181ccb0` — fix(nodes): embeddings nodes read their expressions
