---
title: Vector search (RAG)
description: Store documents with their embeddings and let a workflow, an agent or a question-and-answer chain search them, in KilasFlow's own database, your PostgreSQL, Qdrant, Pinecone or Supabase.
---

Vector search finds text by meaning. "How long can I send it back?" finds the
paragraph about refunds, though it shares no word with it. That is how an agent
answers from your own documents.

A fresh install can do it without another service. The **Vector Store** node
keeps documents in KilasFlow's own database, and all you bring is a model that
turns text into vectors.

## Fill a store

The nodes, in the order you connect them:

1. **Something that has the text.** An item with a `text` field, from
   [Extract from File](/guides/files/), an HTTP Request, a data table or a Form.
   A `metadata` object on the item is stored beside the text.
2. **Default Data Loader** turns the items into documents.
3. **Recursive Character Text Splitter**, connected to the loader, cuts long
   text into chunks. A search returns whole chunks, so one should hold one idea:
   the default is 1,000 characters, with 200 repeated from the chunk before.
4. **Vector Store**, with **Mode** set to *Insert Documents* and a name in
   **Collection**. The mode decides which inputs the node has, so set it first,
   then connect the loader to **Document**.
5. An **Embeddings** node, connected to **Embedding**.

Each run adds to the collection. Turn on **Clear Store** to replace what is
there: the old documents go only once the new ones have been embedded.

In a loop the store runs once for each batch. **Clear Store** then clears it
each time, so only the last batch stays: leave it off there. Connect one loader
to a store in a loop. With two, the store runs once and the loop can stop there,
so the steps after it are skipped.

Fill and search a collection with the same embeddings model. Vectors from two
models cannot be compared, and a collection refuses a vector of another size.

## Search it

The same store node, with another **Mode**, is the way in:

| Mode | What it is for |
| --- | --- |
| Get Many | A step that searches and passes on what it found. **Query** is the text to look for; left empty, it is the first item's `text`. The Vector Store and the Qdrant, Pinecone and Supabase ones all take **Top K** or **Limit**, how many to return. |
| Retrieve as Tool | A tool of an **AI Agent**, which decides when to search and for what. **Tool description** is all the agent knows about the collection, so say what is in it. |
| Retrieve | For the two nodes below, which ask the store themselves. |

- **Question and Answer Chain** answers one question from the documents, with no
  agent. Connect a chat model and a **Vector Store Retriever** to it, and the
  store to the retriever.
- **Vector Store Tool** is a tool for an agent, like *Retrieve as Tool*, but it
  has a chat model of its own that reads the documents and hands the agent only
  the answer. Use it to keep long passages out of the agent's conversation.

*Get Many* gives one item with the matches in it, closest first:

```json
{
  "collection": "handbook",
  "matches": [
    {
      "text": "Refunds: a customer has 30 days to ask for a refund.",
      "metadata": { "source": "handbook" },
      "distance": 0.43,
      "id": "vecdoc_01a2a1e4-6e33-7204-897c-17494e6f8ea6"
    }
  ]
}
```

**Metadata Filter** narrows a search to documents whose metadata holds the
values you give, such as `{"source": "handbook"}`.

### Better matches

Turn on **Rerank Results** and connect **Reranker Cohere**. The store then finds
as many candidates as **Top K** says, and the reranker reads each one against the
question and keeps its **Top N** best. Search wide and keep few: 20 candidates,
of which 3 stay.

## Choose an embeddings model

**Embeddings** works with OpenAI, OpenRouter, Gemini and anything that speaks
OpenAI's API, a local Ollama included. Azure OpenAI, AWS Bedrock, Cohere, Google
Vertex, Hugging Face and Mistral have a node each. The
[node catalogue](/reference/node-catalogue/) lists them with their credentials.

On PostgreSQL the built-in store takes vectors of 384, 768, 1,024 or 1,536
values, so check the size of a model before you pick it. SQLite takes any size.

## Choose where the documents live

| Store | Good for | Needs |
| --- | --- | --- |
| **Vector Store** on SQLite, the default | Up to a few tens of thousands of chunks | Nothing |
| **Vector Store** on PostgreSQL | Larger collections and many searches at once | The pgvector extension |
| **Postgres PGVector Store** | A table in a database of yours | A `postgres` credential, and the table |
| **Qdrant Vector Store** | A Qdrant server or Qdrant Cloud | A `qdrantApi` credential |
| **Pinecone Vector Store** | A Pinecone index | A `pineconeApi` credential, and the index |
| **Supabase Vector Store** | A Supabase project | A `supabaseApi` credential, the table and its match function |

Documents do not move from one to another. After a switch, store them again.

### KilasFlow's own database

A document belongs to one tenant and one collection, and survives a restart. The
node also has a *Delete Documents* operation, which takes the ids that an insert
or a search gave you.

**On SQLite** a search compares the query with every vector in the collection, by
cosine distance. On a developer laptop that took about 0.1 s over 10,000 chunks
of 1,536 values and about 0.4 s over 50,000, and it keeps growing in step with
the collection. A search also shares the install's single database connection
with everything else the server does.

**On PostgreSQL** an index does the work, so a search does not read every vector.
Euclidean and inner-product distances are there too. The first start runs
`CREATE EXTENSION IF NOT EXISTS vector`, which takes a superuser. The Compose
overlay ships with PostgreSQL and pgvector and such a user. In a shared or
managed database, whoever owns it runs this once:

```sql
CREATE EXTENSION IF NOT EXISTS vector;
```

Without the extension KilasFlow still starts, and logs a warning that names the
statement. The Vector Store node refuses to run, with the same message, until a
start finds the extension. `/api/v1/ready` answers `ok` either way, so it does
not tell you whether vector search works.

### A PostgreSQL table of yours

**Postgres PGVector Store** reads and writes a table that you create. It never
creates one, or the extension:

```sql
CREATE EXTENSION IF NOT EXISTS vector;
CREATE TABLE documents (
  id text PRIMARY KEY,
  text text,
  metadata jsonb,
  embedding vector(1536)
);
CREATE INDEX ON documents USING hnsw (embedding vector_cosine_ops);
```

The column names are the ones n8n and LangChain use, and each can be changed on
the node. Match **Distance strategy** to the operator class of your index, or
PostgreSQL will not use it.

### Qdrant

An insert creates the collection when it is not there, sized to the embeddings
and ranked by cosine. A Qdrant server on this host or a private network, such as
`http://qdrant:6333` beside KilasFlow in Compose, is refused until its exact
`host:port` is in
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/).

### Pinecone and Supabase

Neither node creates anything. The Pinecone index has to exist, with the
dimension of your embeddings model; **Namespace** keeps documents apart in it.
Supabase needs a table with `content`, `metadata` and `embedding` columns and the
SQL function that ranks its rows, `match_documents` unless you name another. It
is the function from Supabase's own LangChain guide.

## Coming from n8n

The Simple Vector Store, PGVector, Qdrant, Pinecone and Supabase stores import
with their loaders, splitters, embeddings and reranker, and go back the same way.
A Simple Vector Store becomes **Vector Store**: n8n loses its documents at a
restart, KilasFlow keeps them. The documents themselves are not part of a
workflow, so run the filling workflow once after an import.
