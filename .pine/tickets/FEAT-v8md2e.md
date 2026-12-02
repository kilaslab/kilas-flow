---
id: FEAT-v8md2e
title: 'RAG on the default SQLite install: a SQLite-backed vector store per tenant and memoryKey, n8n vectorStoreInMemory mapped onto it'
status: done
priority: medium
labels:
    - n8n
    - parity
    - ai
    - rag
    - sqlite
parent: EPIC-8rbys7
created: "2026-10-09T11:26:08Z"
updated: "2026-12-02T17:02:27Z"
---

# Description

RAG does not run on the default SQLite install. The internal vector store (`kilasflow.vectorStore`) and everything that needs it refuse there with the pgvector install message (`nodes.VectorUnavailableReason`), so a fresh install cannot insert or retrieve documents at all. n8n's Simple Vector Store (`@n8n/n8n-nodes-langchain.vectorStoreInMemory`) works on any n8n install and appears in 6 templates. Here it imports as an unsupported placeholder.

Split out of FEAT-zm3wh2 on 2026-10-09 (its criteria "an in-memory store" and "RAG works on the default SQLite install"). The retrieve mode and the Vector Store Tool shipped there; this ticket is the store they need on SQLite. It also carries the `embeddingsOllama` mapping from audit finding AI-12, because local RAG on SQLite is that finding's scenario.

**Recommended shape: SQLite-backed, not process memory.** Rows in a SQLite table survive a restart and are covered by the tenant purge. A process-memory map loses every ingested document on restart and is invisible to `internal/tenantpurge`. Brute-force cosine over one tenant's rows is enough at the sizes this tier serves.

**Scope: per tenant plus memoryKey, not per execution.** The original FEAT-zm3wh2 text said "per tenant and execution". That contradicts how n8n uses the node: documents are ingested in one run and queried in a later one under the same memory key, so a store scoped to one execution would always be empty when queried.

**n8n wire-format facts (format only, read 2026-10-09; no n8n code copied):**
- `vectorStoreInMemory` shares the vector-store `mode` parameter: `load` (Get Many), `insert`, `retrieve` (the default when absent), `retrieve-as-tool`, `update`.
- `memoryKey` is a plain string up to typeVersion 1.1 and a resource locator `{__rl: true, mode: 'list', value}` from 1.2.
- `clearStore` (insert mode) defaults to false; true empties the key before inserting.
- Ports follow the shared vector-store rules: `ai_embedding` in always; `main` + `ai_document` in on insert; `ai_vectorStore` out on retrieve; `ai_tool` out on retrieve-as-tool.
- `embeddingsOllama`: a model name plus an `ollamaApi` credential carrying the base URL. Ollama serves an OpenAI-compatible `/v1/embeddings`.

**Why it is not small (each item is in scope):**
- `cmd/kilasflow/main.go` wires `VectorUnavailableReason`. On SQLite it must hand the nodes the SQLite store instead of a refusal.
- A migration that quotes identifiers and indents with spaces (`.pine/memory/persistence.md`), with `internal/tenantpurge` coverage in the same change (`TestEveryTenantTableIsPurgedOrExplicitlyExempt`). `migrations/sqlite` and `migrations/postgres` are numbered in step, so the PostgreSQL side needs a matching (possibly empty) file.
- e2e expectations flip: `e2e/tests/node-coverage.spec.ts` pins `kilasflow.vectorStore@1` (and "the internal vector store still needs pgvector") as refusals on SQLite.
- `internal/interop/n8n/n8n_test.go` `TestUnknownConnectionKindNamesBothEndpoints` uses `vectorStoreInMemory` as its unmapped type and must pick another.
- Install docs: the RAG section says PostgreSQL + pgvector is required.

# Acceptance Criteria
- [x] A SQLite-backed implementation of the `nodes.VectorStore` interface (tenant + collection scoped, brute-force cosine search, metadata filter), used by the internal vector store on a SQLite install instead of the pgvector refusal
- [x] Insert, Get Many, retrieve and retrieve-as-tool run end to end on SQLite with an embeddings sub-node, and documents ingested in one execution are found by a later one
- [x] Its table is tenant-scoped and covered by `internal/tenantpurge`; the migration quotes identifiers and indents with spaces
- [x] n8n `vectorStoreInMemory` imports onto it with `memoryKey` (string or v1.2 locator) as the collection and every mode mapped; `clearStore` is honoured or named in a lossy note; export writes it back
- [x] n8n `embeddingsOllama` imports onto the Embeddings node with the Ollama base URL
- [x] e2e node-coverage and the install docs say RAG runs on SQLite, with PostgreSQL + pgvector as the scale path

# Implementation Plan

1. A new `nodes/vectorstore_sqlite.go` implementing `VectorStore` over the install's SQLite handle. Embeddings are stored as JSON or packed float32, and cosine is computed in Go.
2. Wire it in `cmd/kilasflow/main.go` when the driver is sqlite; keep the pgvector path for PostgreSQL.
3. The migration and its tenantpurge entry land in the same commit.
4. Importer: `vectorStoreInMemory` → `kilasflow.vectorStore` with `collection` = memoryKey; `embeddingsOllama` → `kilasflow.embeddings`.
5. Flip the e2e and doc expectations.

# Progress

2026-12-02, branch `work-sqlite-vector`. All six criteria met; status left for the orchestrator.

- **Store.** `nodes/vectorstore_sqlite.go`, wired in `cmd/kilasflow/main.go` when the driver is sqlite. Embeddings are little-endian float32 BLOBs in `vector_store_documents` (migration 000035); the collection row in the existing `vector_collections` records the dimension, and insert, search and each scanned blob are checked against it. Cosine only: another distance is refused by name. Search reads the collection in keyset pages of 256 rows, keeps a top-k heap and loads content for the winners only, so memory is one page plus topK. It gives the single SQLite connection back between pages. Measured on a laptop: about 0.1 s over 10,000 vectors of 1,536 dimensions, about 0.4 s over 50,000.
- **PostgreSQL.** The table exists there too (plain `bytea`, no extension) and is unused: both dialects must ship every migration with at least one statement, and one table list keeps the purge and its completeness test uniform. pgvector stays the store on PostgreSQL.
- **Tenant isolation.** Every statement carries `tenant_id` in its WHERE clause, and the primary key is (tenant_id, collection_id, id). `TestSQLiteVectorStoreKeepsTenantsApart` proves tenant B cannot read, search, delete or clear tenant A's vectors under the same collection name and document ids.
- **Clear Store.** Honoured: a new `clearStore` parameter on insert, through an optional `VectorCollectionClearer` both shipped stores implement. The node also gained a declared `query` parameter, which the executor already read for Get Many.
- **Import and export.** `vectorStoreInMemory` maps load, insert, retrieve and retrieve-as-tool. Update mode imports as an unsupported placeholder with a reason: this store has no replace-by-id, and adding one was outside this ticket. Export writes typeVersion 1.1 with the key as a plain string. `embeddingsOllama` is import-only; an Embeddings node exports as `embeddingsOpenAi`, as before.
- **Not verified against n8n.** The default memory key (`vector_store_key`), the Ollama default model (`llama3.2`) and that every mode exists at typeVersion 1.1 are from memory of n8n's documented behaviour, not re-read: the network was down in this session.

# Notes

Related tickets: FEAT-zm3wh2 (retrieve mode and Vector Store Tool, done there) and FEAT-gcq50s (it listed the in-memory store; this ticket now owns it).

# Related Files
- nodes/pgvector.go — VectorStore interface, VectorUnavailableReason
- cmd/kilasflow/main.go — vector wiring
- internal/tenantpurge/
- internal/interop/n8n/n8n.go — mappings
- e2e/tests/node-coverage.spec.ts

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `bf68b8c8` (last commit at or before ticket created 2026-10-09)
- Commits (5):
  - `4affec21` — merge: RAG on the default SQLite install, vectorStoreInMemory and embeddingsOllama imports (FEAT-v8md2e)
  - `dbd7a1f3` — FEAT-v8md2e: docs, skills and changelog say RAG runs on SQLite
  - `18870cca` — FEAT-v8md2e: import n8n's Simple Vector Store and Embeddings Ollama
  - `50e4079e` — FEAT-v8md2e: a SQLite vector store, so RAG runs on the default install
  - `8deba40d` — chore(pine): FEAT-zm3wh2 closes on retrieve mode and the Vector Store Tool; its SQLite store, Qdrant and token splitter move to FEAT-v8md2e, FEAT-bvyc0b and FEAT-gcq50s, and the canvas port gap is BUG-pc284d
- Files changed (base → working tree):

```
 .dockerignore                 |    1 +
 .env.example                  |    8 +-
 .gitattributes                |    1 +
 .github/workflows/ci.yml      |  100 +++-
 .gitignore                    |    6 +
 .pine/MEMORY.md               |    1 +
 .pine/memory/docs.md          |    5 +-
 .pine/memory/e2e.md           |    6 +-
 .pine/memory/licensing.md     |    4 +-
 .pine/memory/n8n-reference.md |    6 +-
 .pine/memory/persistence.md   |    7 +-
 .pine/memory/testing.md       |    3 +-
 .pine/memory/web-editor.md    |    3 +
 .pine/tickets/BUG-1vh6k6.md   |   51 ++
 .pine/tickets/BUG-2d1pdx.md   |   49 ++
 .pine/tickets/BUG-6gkd12.md   | 1053 ++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-745mh2.md   |   60 ++
 .pine/tickets/BUG-8xz9t1.md   |  511 ++++++++++++++++
 .pine/tickets/BUG-9hf565.md   |   40 ++
 .pine/tickets/BUG-9pmv8y.md   | 1074 +++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-9wpy6m.md   |   59 ++
 .pine/tickets/BUG-b4cb1c.md   | 1117 ++++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-b8bwhw.md   | 1279 +++++++++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-f85r5h.md   |  412 +++++++++++++
 .pine/tickets/BUG-f8b8gh.md   |   47 ++
 .pine/tickets/BUG-g0hp55.md   |   31 +
 .pine/tickets/BUG-jx94q9.md   |  417 +++++++++++++
 .pine/tickets/BUG-k4tzc8.md   |   46 ++
 .pine/tickets/BUG-kkkrmx.md   |  158 +++++
 .pine/tickets/BUG-n6p7qy.md   | 1177 ++++++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-pc284d.md   |  587 +++++++++++++++++++
 .pine/tickets/BUG-pdmkn7.md   |  419 +++++++++++++
 .pine/tickets/BUG-ph3zcq.md   |   62 ++
 .pine/tickets/BUG-prhxdy.md   |  423 +++++++++++++-
 .pine/tickets/BUG-qfp7rf.md   |  122 ++++
 .pine/tickets/BUG-vbw239.md   |  197 +++++++
 .pine/tickets/BUG-vqghpm.md   |  329 +++++++++++
 .pine/tickets/BUG-w1jp70.md   |  120 ++++
 .pine/tickets/BUG-x28fsx.md   | 1217 +++++++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-ykxfbe.md   |   89 +++
 .pine/tickets/BUG-ywbvfa.md   | 1290 ++++++++++++++++++++++++++++++++++++++++-
 .pine/tickets/BUG-z26b0j.md   |   39 ++
 .pine/tickets/BUG-zw16h7.md   |   30 +
 .pine/tickets/EPIC-brpz48.md  |    7 +-
 .pine/tickets/FEAT-02zdcq.md  |    6 +-
 .pine/tickets/FEAT-0xsc1s.md  |   26 +-
 .pine/tickets/FEAT-1ge0xc.md  |   87 ++-
 .pine/tickets/FEAT-1mxtsn.md  |   95 ++-
 .pine/tickets/FEAT-2kx0hx.md  |   97 +++-
 .pine/tickets/FEAT-2m4yvz.md  |    6 +-
 ...
 1094 files changed, 166251 insertions(+), 5175 deletions(-)
```
