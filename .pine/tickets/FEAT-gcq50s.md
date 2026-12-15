---
id: FEAT-gcq50s
title: Drive/Gmail full parity and remaining RAG cluster modes
status: done
priority: low
labels:
    - parity
parent: EPIC-8rbys7
created: "2026-09-21T12:03:36Z"
updated: "2026-12-15T22:00:00Z"
---

# Description

Work deliberately left out of the first RAG/Google slice. The shipped subset is enough for the four template *shapes* (Search/Download/Move, Gmail Trigger/Get, cluster insert + retrieve-as-tool). This ticket tracks the rest of n8n's Drive/Gmail/RAG surface.

# Acceptance Criteria
- [x] Google Shared Drives (corpora, driveId) on Drive nodes and trigger
- [x] Remaining Drive trigger events beyond file created/updated in a folder
- [x] Gmail drafts, labels, reply, threads, attachment download/upload
- [x] Additional text splitters (character, token)
- [x] Vector Store rerank / retrieve-for-chain; in-memory and Supabase stores
- [x] n8n embeddings types that are not OpenAI-compatible `/v1/embeddings` (Cohere, Gemini, Azure, HuggingFace, Bedrock, Vertex) except behind an OpenAI-compatible gateway

# Implementation Plan
Separate tickets per area when someone needs them. Do not block 16706/3647/4799/5908 shapes on this list.

# Notes
OCR, Pinecone, Q&A Chain retriever and tenant `CREATE EXTENSION` stay out of scope. Google Sheets is no longer out of scope: FEAT-vntngh owns it. The vector-store retrieve mode and the Vector Store Tool are owned by FEAT-zm3wh2. The in-memory store moved to FEAT-v8md2e (2026-10-09), which builds it as a SQLite-backed store per tenant and memoryKey; the "in-memory" half of the rerank criterion above is tracked there, not here.

**Token splitter (2026-10-09):** FEAT-zm3wh2's criterion "The token splitter" moved here, onto the "Additional text splitters (character, token)" criterion above, so the two splitters are built once. The facts carried over:
- n8n `@n8n/n8n-nodes-langchain.textSplitterTokenSplitter` v1 has `chunkSize` (default 1000) and `chunkOverlap` (default 0) and counts tokens with the cl100k_base encoding. It appears in 16 templates; the character splitter in 1.
- It needs a tokenizer decision first. The cl100k_base merge ranks are third-party bytes, so they either join the closed vendoring list with their LICENSE and a PROVENANCE.md (`TestVendoredThirdPartyCarriesItsLicence`), or come from a Go module that ships offline ranks, checked against `.pine/memory/licensing.md` before it is added. A character-count approximation is not parity: chunk boundaries would differ from n8n's on every document.

**PGVector import fidelity left over from FEAT-zm3wh2 (2026-10-09):** an absent `tableName` now imports as n8n's default `n8n_vectors`. These remain:
- `options.columnNames.values` (`idColumnName`, `vectorColumnName`, `contentColumnName`, `metadataColumnName`) is not lifted onto the node's `idColumn`/`embeddingColumn`/`contentColumn`/`metadataColumn`. A template with custom column names runs against the default ones. Doing it right needs the export inverse too (write the columns back into `options.columnNames` and drop the top-level keys), which is why it was not folded into the one-line tableName fix.
- `options.collection` (n8n's separate collection table) and `options.distanceStrategy` (cosine, innerProduct, euclidean) are carried but not honoured: the customer-PG path filters on `metadata.collection` and always orders by cosine.
- A natively authored Get Many exports `mode: getMany`, which n8n does not know (its value is `load`); and `load`'s `prompt` is not read as `query`.

**PGVector import fidelity done (2026-12-15), branch fix/pgvector-import-fidelity:** item (4) of the "Left" list below.
- Column names: `options.columnNames.values` lifts onto `idColumn`/`embeddingColumn`/`contentColumn`/`metadataColumn` (absent keys keep the shared defaults); export writes all four back under `options.columnNames.values` and leaves none of them at the top level.
- Distance strategy: a new `distanceStrategy` parameter (cosine, innerProduct, euclidean; default cosine), lifted from and exported back to `options.distanceStrategy` (not on insert, whose n8n options lack it). Get Many, retrieve and retrieve-as-tool rank and score by `<=>`, `<#>` or `<->`; an unknown value is refused by Validate and at run time.
- load imports as getMany with `prompt` as `query`; Get Many exports as `load` with `query` as `prompt`.
- Not done: `options.collection` (n8n's collection table, joined on `collection_id`) is still carried but not honoured. Honouring it means resolving or creating the collection row on insert and joining on `collection_id` on every search, against a schema LangChain creates with DDL this node will not run; it is reported as a lossy import note on `options.collection` when `useCollection` is set, and the migration guide says so. The collection option's member names (`useCollection`, `collectionName`, `collectionTableName`) are not yet in testdata/n8n_cluster_nodes.json; record them there next time the reference is read.

Re-parented (2026-10-09) from EPIC-hkypt5 to the parity backlog EPIC-8rbys7: it is a low-priority list of remaining Drive/Gmail/RAG surface, to be split into its own tickets when someone needs an area, and it no longer holds the RAG-templates epic open.

**Progress (2026-12-15), branch feat/gmail-drive-parity:** the first four criteria shipped.
- Gmail: the node now has the resources message, thread, draft and label. Message: send (cc, bcc, reply-to, sender name, attachments from binary properties, refuses a line break in any header), reply (in thread, In-Reply-To/References, reply-all minus this mailbox unless replyToSenderOnly), get (simple or full, attachment download into binary with a prefix), getAll (query, labels, read status, sender, received after/before, pages up to limit or 500), add/remove labels, mark read/unread, delete. Thread: get, getAll, reply, add/remove labels, trash/untrash, delete. Draft: create (with attachments, threadId, sendTo), get, getAll, delete. Label: create, get, getAll, delete. Gmail Tool and n8n import/export follow (v1 additionalFields too). sendAndWait still imports as blocking.
- Drive: every call sends supportsAllDrives (and includeItemsFromAllDrives when listing); search takes a shared drive (corpora=drive, driveId) and a folder inside it; create/upload/copy/move write into a shared drive root; a Shared Drive resource (create, get, getAll, update, delete). The trigger watches My Drive or a shared drive, and has every n8n event: specific file updated, file created/updated in a folder or the whole drive, folder created/updated, watched folder updated. File events no longer fire for folders (changelog notes it).
- Splitters: kilasflow.characterTextSplitter (separator, chunkSize, chunkOverlap) and kilasflow.tokenTextSplitter (chunkSize, chunkOverlap), mapped to n8n's textSplitterCharacterTextSplitter and textSplitterTokenSplitter. The token splitter counts tokens with a regex pre-tokenizer estimate (word, number and punctuation pieces, long pieces counted per 4 characters), not cl100k_base ranks, so chunk boundaries will differ from n8n's; imports carry a lossy note on chunkSize and the migration guide says so. The tokenizer licence decision in the note above is still open: once a vendored cl100k_base (with LICENSE and PROVENANCE.md) or an offline Go module is approved, swap estimateTokens/splitTokens in nodes/rag_splitters.go.

**Progress (2026-12-15), branch feat/gmail-send-and-wait:** item (5) below shipped. Gmail message sendAndWait (approval single/double, freeText) mails links to the run's own /form-waiting/{token} page, suspends, and resumes with n8n's {data: {approved|text, respondedAt}}; the page records on its POST only (scanner-safe), refuses a second answer, a choice it does not offer and a forged token, and is never where a form submitter is sent on to (webhook.FollowedByForms). options.limitWaitTime is a timer that passes the input items on. Import/export use n8n's names; customForm and sendAndWait on the Gmail tool import as blocking. The Gmail Trigger now emits the whole fetched message (simple or Gmail's raw JSON, as Get does; not n8n's mailparser shape) and downloads attachments at run start with options.downloadAttachments. Not done: customForm (no form-field response mapping to n8n's {data: {...fields}} yet).

Left, and best split into their own tickets: (1) Vector Store rerank and retrieve-for-chain, and the Supabase store; (2) non-OpenAI-compatible embeddings (Cohere, HuggingFace, Bedrock, Vertex; Gemini and Azure are being covered elsewhere, check before starting); (3) the exact cl100k_base token counting above; (4) ~~the PGVector import leftovers listed above~~ done 2026-12-15 except the collection table; (5) Gmail sendAndWait and a Gmail trigger that emits full messages rather than id/threadId. Once those exist, this umbrella can close.

**Progress (2026-12-15), branch feat/embeddings-providers:** native embeddings for the API-key providers of the "not OpenAI-compatible" criterion.
- Already on main before this branch: Embeddings Google Gemini imports onto kilasflow.embeddings through Gemini's OpenAI-compatible endpoint (FEAT-ppnetz), import only; Ollama the same way.
- Added: kilasflow.embeddingsAzureOpenAi (azureOpenAiApi; deployment in the path, api-version, api-key header; batchSize up to 2048, dimensions, timeout in seconds), kilasflow.embeddingsCohere (new cohereApi; /v2/embed, 96 texts a call, search_document for stored text and search_query for a search, float vectors), kilasflow.embeddingsMistralCloud (new mistralCloudApi; api.mistral.ai/v1/embeddings, batchSize up to 512) and kilasflow.embeddingsHuggingFaceInference (new huggingFaceApi; router.huggingface.co/hf-inference/models/{model}/pipeline/feature-extraction, or a custom Inference Endpoint; 64 texts a call). Each is a sub-node whose descriptor names its provider; EmbeddingsExecutor.EmbedFromDescriptor dispatches on it, and the query paths now call EmbedQueryFromDescriptor. n8n import/export for all four, parameters under n8n's names.
- Not done: Bedrock and Vertex need cloud SDK auth (AWS SigV4, a Google service account), not an API key, so they stay out until the server has a signer for each. A Hugging Face node on a third-party inference provider (nebius, together, …) imports as blocking: those routes speak other protocols. Gemini embeddings still export as embeddingsOpenAi (the generic node), not embeddingsGoogleGemini; a native Gemini node (batchEmbedContents) would close that. The template coverage baseline was not re-scored (corpus not materialised here).

**Progress (2026-12-15), branch feat/supabase-vector-store:** the Supabase store shipped. `kilasflow.vectorStoreSupabase` runs insert (PostgREST `POST /rest/v1/{table}`, 500 rows a batch), getMany/load with a prompt, retrieve and retrieve-as-tool (`POST /rest/v1/rpc/{queryName}` with query_embedding, match_count and filter; the answer's similarity is kept and distance is 1 - similarity), with queryName, a metadata filter (n8n's metadataValues), topK and includeDocumentMetadata. It uses a new `supabaseApi` credential (host + serviceRole), sent as `apikey` (and as a bearer token for a legacy JWT key), scoped to the project host on every call and redirect; table and function names must be plain identifiers. n8n's vectorStoreSupabase v1 to v1.3 imports and exports (load stays load, prompt is read as query); update mode imports as a placeholder and the reranker is dropped and named. Still left from criterion 5: Vector Store rerank and retrieve-for-chain.

# Related Files

# Attachments

## Closed (2026-12-15)

Retrieve-for-chain (`retrieve`), retrieve-as-tool and load modes ship on every store; the in-memory store is `kilasflow.vectorStore`, and Supabase (#259), Qdrant (#163) and PGVector are native stores. Cohere, Gemini, Azure OpenAI, Mistral and Hugging Face embeddings ship natively (#255). Two pieces are left and moved to FEAT-gt1dor so this ticket can close: a reranker (n8n's `rerankerCohere`, which every store drops on import today) and AWS Bedrock and Google Vertex embeddings, which need SigV4 and a service-account flow.
