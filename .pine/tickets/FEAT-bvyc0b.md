---
id: FEAT-bvyc0b
title: Qdrant vector store over REST
status: done
priority: medium
labels:
    - n8n
    - parity
    - ai
    - rag
parent: EPIC-8rbys7
created: "2026-10-09T11:26:15Z"
updated: "2026-12-15T00:00:00Z"
---

# Description

Qdrant is the most-used vector store in n8n templates after PGVector: 22 templates (audit finding NG-13). `@n8n/n8n-nodes-langchain.vectorStoreQdrant` imports here as an unsupported placeholder, so every one of those templates is blocked.

Split out of FEAT-zm3wh2 on 2026-10-09 (its criterion "Qdrant over REST"). The vector-store `retrieve` mode and the Vector Store Tool shipped there, so a Qdrant store only has to implement the store itself. The ports, the retrieve descriptor and the agent tools already exist.

Qdrant speaks plain REST, so no driver or SQL is needed. Collections are created with a vector size and distance, points are upserted with a payload, and a similarity query returns scored points.

**n8n wire-format facts (format only, read 2026-10-09; no n8n code copied):**
- Credential type `qdrantApi`: `qdrantUrl` and `apiKey`.
- `qdrantCollection` is a resource locator (`{__rl: true, mode: 'list'|'id', value}`).
- `options.contentPayloadKey` defaults to `content`; `options.metadataPayloadKey` defaults to `metadata`.
- `options.collectionConfig` is JSON for collection creation (vector size and distance).
- `options.searchFilterJson` is a Qdrant filter object applied to retrieval.
- It shares the vector-store `mode` parameter: `load` (Get Many), `insert`, `retrieve` (the default when absent), `retrieve-as-tool`, `update`. Ports follow the shared vector-store rules.

**Sequencing:** it needs a `qdrantApi` credential type with a domain scope. The URL is tenant-supplied, so the credential's allowed domains and the outbound policy must bind it exactly as they bind an HTTP Request. Land it after the credential-type work in the 2026-10-09 wave.

# Acceptance Criteria
- [x] A `qdrantApi` credential type (URL + API key) with a domain scope
- [x] A Qdrant vector store node over REST through `safehttp`: insert (creating the collection when absent), Get Many, retrieve (`ai_vectorStore` out) and retrieve-as-tool, with the payload keys `content`/`metadata` by default
- [x] The Vector Store Tool and the agent's retrieve-as-tool run over it
- [x] n8n `vectorStoreQdrant` imports with its collection locator, payload keys and search filter, and exports back
- [x] Tests reach an httptest Qdrant stub through `outbound.allowed_private_endpoints` (never `allow_private_networks`), and one test proves a different loopback port is still refused

# Progress (2026-12-15)

All five criteria are met on branch feat/qdrant-vector-store.

- `qdrantApi` (`internal/credentials/builtin.go`): `qdrantUrl` plus an optional `apiKey`, which is sent in the `api-key` header. The default domain scope is the URL's host. The type has rows in the credentials page's catalogue and default-domains tables.
- `kilasflow.vectorStoreQdrant` (`nodes/vectorstore_qdrant.go`) speaks REST through a `safehttp` client built from the outbound policy. Modes:
  - insert: creates the collection when GET returns 404. The size is the embeddings' dimension, the distance is cosine, and `collectionConfig` can override both. Points are upserted in batches of 100 with `wait=true`, and ids that are not UUIDs become name-based UUIDs.
  - Get Many: a search with `searchFilterJson`.
  - retrieve: emits the `vectorStoreSource` descriptor with backend `qdrant`.
  - retrieve-as-tool.
  - update is refused.

  The payload keys default to `content` and `metadata`. The key is redacted from errors, and the descriptor never carries the URL or the key.
- The agent's retriever (`nodes/ai.go`) gains a `qdrant` backend, which serves both the Vector Store Tool and retrieve-as-tool.
- n8n mapping (`internal/interop/n8n/vectorstore_qdrant.go`):
  - On import, the locator mode is kept. Payload keys, `collectionConfig` and `searchFilterJson` are carried. No mode means retrieve, and `load` means getMany.
  - An update-mode store imports as a placeholder. Unknown options and the reranker are reported as dropped.
  - On export, the node goes out as version 1.3.
- Tests: `nodes/vectorstore_qdrant_test.go` covers the node; `internal/interop/n8n/qdrant_import_test.go` covers import and export.
  - The node tests reach the httptest stub through `AllowedPrivateEndpoints` only.
  - `TestQdrantRefusesALoopbackPortThePolicyDoesNotList` shows that a second loopback port is refused, both by the node and by the agent's retriever.
- Also registered in:
  - the editor: aliases, a new `hexagon` glyph, and port resolution in `ports.ts`;
  - the e2e tier lists, plus a bare-node 422 check.

# Implementation Plan

A new `nodes/vectorstore_qdrant.go` with the node definition and executor. On retrieve it emits the same `vectorStoreSource` descriptor the other stores emit, and the agent's retriever gains a `qdrant` backend. The importer mapping goes in a new file under `internal/interop/n8n/`.

# Notes

Related tickets: FEAT-zm3wh2 (retrieve mode and Vector Store Tool) and FEAT-gcq50s (remaining RAG surface).

# Related Files
- nodes/vectorstore_tool.go — the retrieve descriptor and answer tool this store plugs into
- internal/credentials/builtin.go — credential types
- internal/interop/n8n/n8n.go — mappings
