---
id: FEAT-gt1dor
title: 'RAG leftovers: Cohere reranker on vector stores, Bedrock and Vertex embeddings'
status: todo
priority: low
labels:
    - parity
    - ai
parent: EPIC-8rbys7
created: "2026-12-15T22:00:00Z"
updated: "2026-12-15T22:00:00Z"
---

# Description

Split from FEAT-gcq50s when it closed. n8n stores can take a reranker sub-node (`@n8n/n8n-nodes-langchain.rerankerCohere`); KilasFlow's stores drop it on import with an issue, so results come back in similarity order. n8n's `embeddingsAwsBedrock` and `embeddingsGoogleVertex` import as placeholders.

# Acceptance Criteria
- [ ] A Cohere reranker node plugs into a store's reranker slot in retrieve, retrieve-as-tool and load modes, and n8n's `rerankerCohere` imports onto it
- [ ] Bedrock embeddings sign with SigV4 from an `aws` credential, and n8n's node imports onto it
- [ ] Vertex embeddings sign with a Google service account, and n8n's node imports onto it

# Implementation Plan

Reranker: one call to Cohere's `/v2/rerank` with the store's matches, keep top N, carry the relevance score. Bedrock: `InvokeModel` for Titan and Cohere embedding models. Vertex: reuse the `googleApi` service-account token minting from the Sheets node.
