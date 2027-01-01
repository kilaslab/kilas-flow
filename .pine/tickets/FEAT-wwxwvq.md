---
id: FEAT-wwxwvq
title: Importer mappings and RAG template fixtures
status: done
priority: high
labels:
    - n8n
    - rag
deps:
    - FEAT-yxpj0d
    - FEAT-wsd0vg
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:52Z"
---

# Description

Advertise mappings and prove the four template *shapes* with hand-authored fixtures. Do not commit n8n.io JSON (3647 is CC BY-NC-SA). Do not claim official template-library support.

# Acceptance Criteria
- [x] Mappings: embeddingsOpenAi, vectorStorePGVector, documentDefaultDataLoader, textSplitterRecursiveCharacterTextSplitter, extractFromFile, googleDrive, googleDriveTrigger, gmail, gmailTrigger
- [x] Fixtures 16706, 3647, 4799, 5908 import without placeholders and compile after local credential rebind
- [x] Embeddings OpenAI import sets `mode=cluster`
- [x] Fixture `_source` states they are KilasFlow-authored shapes, not n8n.io exports

# Implementation Plan
`SupportedMappings()` plus testdata JSON written here. Compile tests rebind credentials because import drops foreign credential IDs.

# Notes
Evidence of support is fixture activate+compile, not a scrape of n8n.io.

# Related Files
- `internal/interop/n8n/n8n.go`
- `internal/interop/n8n/rag_import_test.go`
- `internal/interop/n8n/testdata/n8n_rag_*.json`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
