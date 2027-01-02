---
id: FEAT-yxpj0d
title: 'Cluster RAG: embeddings descriptors, loader, splitter, retrieve-as-tool'
status: done
priority: high
labels:
    - rag
    - ai
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:47Z"
---

# Description

Imported n8n RAG graphs attach embeddings, a document loader, and a recursive splitter on typed `ai_*` ports. KilasFlow already ran sequential `main` embeddings against the install pgvector store. Cluster mode must emit a `$ai` descriptor (`kind=embeddings`) that the Vector Store parent calls, matching chat-model sub-nodes.

# Acceptance Criteria
- [x] `kilasflow.embeddings` with `mode=cluster` has no main input and emits a single embedding-port `$ai` descriptor without calling the provider
- [x] Native sequential embeddings on `main` still embed each item's `text`
- [x] `kilasflow.documentLoader` and `kilasflow.textSplitter` produce `pageContent` chunks
- [x] Vector Store `mode=insert` / `retrieve-as-tool` use `ai_embedding` and `ai_document` / `ai_tool` ports
- [x] Agent `toolFrom` invokes a vector store tool and returns `matches`

# Implementation Plan
PortsFor on embeddings and vector store by `mode`. Cluster embeddings never POST `/embeddings`; the parent calls `EmbedFromDescriptor`.

# Notes
Compiler requires incoming `main` whenever Inputs include main, so cluster embeddings must use `PortsFor` with `Inputs: nil`.

# Related Files
- `nodes/rag.go`
- `nodes/pgvector.go`
- `nodes/ai.go`
- `nodes/rag_test.go`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
