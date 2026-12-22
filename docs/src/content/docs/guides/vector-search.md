---
title: Vector search (RAG)
description: Store documents with their embeddings and let a workflow or an agent search them, on SQLite, PostgreSQL with pgvector, or Qdrant.
---

A fresh install can already do this. Add a **Vector Store** node, connect an
**Embeddings** node to it, and it stores and finds documents in KilasFlow's own
database. An imported n8n workflow with a Simple Vector Store works the same
way. Documents belong to one tenant and one collection, and survive a restart.

Where the documents live decides how much you can store:

| Store | Good for | Needs |
| --- | --- | --- |
| SQLite, the default | Up to a few tens of thousands of chunks | Nothing |
| PostgreSQL | Larger collections and many searches at once | The pgvector extension |
| Qdrant | A Qdrant server you already run | A `qdrantApi` credential |

Documents do not move from one to another. After a switch, store them again.

## On SQLite

A search is exact and unindexed: it compares the query with every
vector in the collection, by cosine distance. That suits a collection of up to a
few tens of thousands of chunks. On a developer laptop one search took about
0.1 s over 10,000 chunks of 1,536 dimensions and about 0.4 s over 50,000, and
the time keeps growing in step with the collection. A search also shares the
install's single database connection with everything else the server does.

## On PostgreSQL

The indexes of pgvector do not read every vector, so searches stay fast as a
collection grows. It also adds the Euclidean and inner-product distances.

On PostgreSQL the migration `000006_vector_store` runs
`CREATE EXTENSION IF NOT EXISTS vector` and creates one table for each embedding
size it supports: 384, 768, 1024 and 1536. A collection has to use one of those.

pgvector is not a trusted extension, so creating it takes a superuser. The
Compose overlay pins `pgvector/pgvector:pg17` and makes its user one. In a shared
or managed database, whoever owns it runs the statement once:

```sql
CREATE EXTENSION IF NOT EXISTS vector;
```

Without the extension KilasFlow records that migration as skipped, logs a
warning that names `CREATE EXTENSION vector`, and starts. The vector nodes
refuse with the same message until a start finds the extension. So
`/api/v1/ready` answering `ok` does not prove that vector search works.

## On Qdrant

A Qdrant server you already run | A `qdrantApi` credential |

Documents do not move from one to another. After a switch, store them again.

## On SQLite

A search is exact and unindexed: it compares the query with every
vector in the collection, by cosine distance. That suits a collection of up to a
few tens of thousands of chunks. On a developer laptop one search took about
0.1 s over 10,000 chunks of 1,536 dimensions and about 0.4 s over 50,000, and
the time keeps growing in step with the collection. A search also shares the
install's single database connection with everything else the server does.

PostgreSQL with pgvector is the scale path: larger collections, many searches at
once, and the Euclidean and inner-product distances. Its indexes do not read
every vector. Documents do not move between the two backends, so ingest again
after switching.

The **Qdrant Vector Store** node inserts, searches and retrieves for an agent over Qdrant's REST API, with a
`qdrantApi` credential holding the server's URL and, for Qdrant Cloud or a
secured server, its API key. It works on either database backend, since the
documents live in Qdrant. A Qdrant Cloud cluster is reached like any public
service; one on this host or a private network, such as
`http://qdrant:6333` beside KilasFlow in Compose, is refused until its exact
`host:port` is listed in `outbound.allowed_private_endpoints`.
