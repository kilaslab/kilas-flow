---
id: FEAT-gt1dor
title: 'RAG leftovers: Cohere reranker on vector stores, Bedrock and Vertex embeddings'
status: done
priority: low
labels:
    - parity
    - ai
parent: EPIC-8rbys7
created: "2026-12-15T22:00:00Z"
updated: "2026-12-22T05:10:00Z"
---

# Description

Split from FEAT-gcq50s when it closed. n8n stores can take a reranker sub-node (`@n8n/n8n-nodes-langchain.rerankerCohere`); KilasFlow's stores drop it on import with an issue, so results come back in similarity order. n8n's `embeddingsAwsBedrock` and `embeddingsGoogleVertex` import as placeholders.

# Acceptance Criteria
- [x] A Cohere reranker node plugs into a store's reranker slot in retrieve, retrieve-as-tool and load modes, and n8n's `rerankerCohere` imports onto it
- [x] Bedrock embeddings sign with SigV4 from an `aws` credential, and n8n's node imports onto it
- [x] Vertex embeddings sign with a Google service account, and n8n's node imports onto it

# Implementation Plan

Reranker: one call to Cohere's `/v2/rerank` with the store's matches, keep top N, carry the relevance score. Bedrock: `InvokeModel` for Titan and Cohere embedding models. Vertex: reuse the `googleApi` service-account token minting from the Sheets node.

# Progress

- 2026-12-16: AC1 done. `kilasflow.rerankerCohere` (nodes/reranker_cohere.go) emits a reranker descriptor on `ai_reranker`; every store's `useReranker` adds a required Reranker input in getMany, retrieve-as-tool and retrieve. Get Many reranks in the store executor; retrieve-as-tool and retrieve carry the descriptor to the agent's retriever, which reranks after the search. Kept matches carry `relevanceScore` beside the store's own score. The importer maps `rerankerCohere` and carries `useReranker` on all five stores. The template coverage baseline is not regenerated: the corpus is not materialised in this environment.
- 2026-12-22: AC2 and AC3 done. **Neither node has been run against a real AWS or Google account.** The evidence is tests against local stand-ins that verify the signature and the JWT, plus unauthenticated-level probes described below.
  - Bedrock: `kilasflow.embeddingsAwsBedrock` (nodes/embeddings_cloud.go) sends `InvokeModel` for Titan (one text a request, five at once) and Cohere v3/v4 (96 texts, `search_document`/`search_query`). The signer is internal/awssigv4, written from AWS's SigV4 description with no SDK; its tests use eleven vectors from `tests/aws-signing-test-suite/v4` of awslabs/aws-c-auth (among them get-vanilla, get-utf8, get-space-normalized, the query-order pair, get-vanilla-with-session-token, post-sts-header-before and post-x-www-form-urlencoded). No published vector covers a path that was already encoded; the double encoding of `:` and `/` in a model ID is tested against AWS's written rule and an independent verifier in the test's fake.
  - Credential `aws` (internal/credentials/aws.go): region, access key ID, secret, session token, under n8n's keys. Default scope is the region's `bedrock-runtime` and `sts` hosts. Its test is STS `GetCallerIdentity`. Refused for a generic HTTP request. n8n's `temporaryCredentials` switch and custom endpoints are not fields; Assume Role and the host's own identity are not implemented and import as blocking.
  - Vertex: `kilasflow.embeddingsGoogleVertex` calls `publishers/google/models/<model>:predict` with a `cloud-platform` token from the `ServiceAccountTokens` cache the Sheets node uses. `googleApi` gained `region`, n8n's key. 250 texts and about 20,000 tokens a request in us-central1, 5 texts elsewhere, 1 for `gemini-embedding-001`. `gemini-embedding-2` is refused (it is `embedContent`, not `predict`).
  - Both: regions, locations, projects and models are held to patterns before a URL is built; no redirect is followed; 429 and 5xx are sent again twice with the chat models' pacing; the first failure stops the other batches.
  - Import and export: `embeddingsAwsBedrock` and `embeddingsGoogleVertex` map by name and round-trip. The project locator comes back in mode `id`. A Vertex node with no region gets a note, because n8n keeps the region in the credential.
  - Engine test: TestCloudEmbeddingsInsertAndRetrieveThroughTheEngine inserts and searches over the SQLite store through each provider, and another tenant finds nothing.
  - Checked against the real services as far as an invalid key goes: STS and `bedrock-runtime.us-east-1` answered AWS's documentation example key with 403 InvalidClientTokenId and UnrecognizedClientException, and the us-central1, global and eu Vertex hosts answered the predict path with 401. That proves the hosts and paths, not a signature AWS accepts.
  - Read in the official documentation: Titan v1/v2, Cohere v3 and v4 bodies and answers, InvokeModel's URI and errors, Vertex's v1 discovery document (path, hosts, scopes). Not readable from here: Google's text-embeddings page, so its limits come from LangChain4j's documentation and the constants in LangChain's Google package (250 stepping down to 5 texts, 20,000 tokens), and the instance's `task_type` from the same places.
  - Not done: a model picker from the account's catalogue, a dimensions option for Vertex (n8n has none), brand logos for the two nodes (lucide glyphs).
- 2026-12-22, independent review: an import on a model the node cannot run (a Bedrock model that is neither Titan nor Cohere, `gemini-embedding-2`) is now blocked with the reason; a run cancelled during a retry's wait reports the cancellation; `GET /api/v1/credential-types` gained `defaultDomainPatterns`, so the form and the reference name the hosts an `aws` or `zendeskApi` key is held to instead of "the host of Region".

# Follow-up (2026-12-22)

A passing failure at Google's token endpoint (429, 5xx, a broken connection, an attempt out of time) is retried as `predict` is, with its `Retry-After`; a refused account is not (`credentials.TransientTokenError`, `TestVertexAsksForItsTokenAgainAfterAPassingFailure`). `maxRetries` is followed to 10 at most. The migration guide says that Cohere v3 on Bedrock cuts long texts silently (`truncate` defaults to `END`, per AWS's parameter page) and how to have them refused.
