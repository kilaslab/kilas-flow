---
title: Vector search (RAG)
description: Store documents with their embeddings, and let a workflow or an agent search them by meaning. In KilasFlow's own database, your PostgreSQL, Qdrant, Pinecone or Supabase.
---

Vector search finds text by meaning, so an agent can answer from your own documents. The
**Vector Store** node keeps them in KilasFlow's own database. All you bring is a model
that turns text into vectors.

## Fill a store

1. Start with a node that gives items with a `text` field, such as [Extract from
   File](/guides/files/), an HTTP Request or a data table. A `metadata` object on the
   item is stored beside the text.
2. Add a **Default Data Loader** after it. If the text is somewhere else on the item,
   write an expression such as `{{ $json.body.text }}` in its **Text** field. The values
   under **Metadata** take expressions too, and are stored beside the text. **Text
   field** and **Metadata field** take the name of a field instead, such as `body`.

   For items that carry a file, such as a PDF from a download, set **Type of data** to
   *Files*. The loader reads the text of PDF, Word (`.docx`), plain text, CSV, Markdown,
   HTML, XML and JSON files. A scanned PDF has none. Save an old `.doc` as `.docx` first. If
   a file comes with a wrong type, set **File format**.
3. Add a **Vector Store**. Set **Mode** to *Insert documents* first, because the mode
   decides which inputs the node has, and give a name in **Collection**. Then connect the
   loader to its **Document** input.
4. Connect a **Recursive Character Text Splitter** to the loader. It cuts long text into
   chunks, of 1,000 characters with an overlap of 200 unless you change it. A search
   returns whole chunks.
5. Connect an **Embeddings** node to **Embedding**.

Each run adds to the collection. Turn on **Clear store** to replace what is there, once
the new documents are ready.

In a loop, leave **Clear store** off, or only the last batch stays.

![The finished workflow: a form, Extract From File and a Default Data Loader, which hands its documents to the Vector Store above it](../../../assets/guides/vector-fill-light.webp)

Use the same embeddings model to fill and to search, because vectors of two models can't
be compared. A collection refuses only vectors of another size.

## Search it

Use the same store node with another **Mode**:

| Mode | What it is for |
| --- | --- |
| Get many | A step that searches. **Query** is the text to look for. An expression in it is read for each item, and each item gets an answer of its own. Left empty, it is the first item's `text`. **Top K** or **Limit** is how many to return. |
| Retrieve as tool | A tool of an **AI Agent**, which decides when to search. Say in **Tool description** what is in the collection. |
| Retrieve | For the two nodes below. |

![An agent that searches the store: a Vector Store connected to the Tools input, with the same Embeddings node](../../../assets/guides/vector-search-light.webp)

- **Question and Answer Chain** answers one question without an agent. Connect a chat
  model and a **Vector Store Retriever** to it, and the store to the retriever.
- **Vector Store Tool** is a tool for an agent with a chat model of its own. That model
  reads the documents and gives the agent only the answer.

*Get many* gives one item with the matches in it, closest first:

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

To get an item for each document instead, set **Results** to *One item per document*. The
text is then in `{{ $json.document.pageContent }}`. Pinecone always answers this way.

**Metadata filter** narrows a search to documents with the values you give, such as
`{"source": "handbook"}`.

The store's fields, and those of the embeddings model, the splitter and the reranker
connected to it, take expressions. In the modes *Retrieve as tool* and *Retrieve* they are
read for each item of the agent or chain that searches, so `docs-{{ $json.tenant }}` in
**Collection** keeps customers apart.

In the mode *Insert documents* they are read for the items that went into the data loader.
All documents of a run go into one store and to one embeddings service. If the items name
different ones, the step fails: put a Loop Over Items with a batch size of 1 before the loader.

A name or a filter in which a value is missing fails, and is not read as a shorter name or
as no filter. Write what to use instead, as in `docs-{{ $json.tenant || 'none' }}`.

For better matches, turn on **Rerank results** and connect **Reranker Cohere**. The
store finds **Top K** candidates, and the reranker keeps its **Top N** best. For
example, find 20 and keep 3 of them.

## Choose an embeddings model

**Embeddings** works with OpenAI, OpenRouter, Gemini and anything that speaks OpenAI's
API, such as a local Ollama. Azure OpenAI, AWS Bedrock, Cohere, Google Vertex, Hugging
Face and Mistral have a [node each](/reference/node-catalogue/).

If your store was made for shorter vectors than the model gives, set **Dimensions** to its
size. OpenAI's `text-embedding-3` models can shorten theirs.

On PostgreSQL, the built-in store takes vectors of 384, 768, 1,024 or 1,536 values.
SQLite takes any size.

## Choose where the documents live

Documents do not move from one store to another, so store them again after a switch.

| Store | Good for | Needs |
| --- | --- | --- |
| **Vector Store** on SQLite, the default | Up to a few tens of thousands of chunks | Nothing |
| **Vector Store** on PostgreSQL | Larger collections and many searches at once | The [pgvector extension](/start/install/#postgresql-requirements) |
| **Postgres PGVector Store** | A table in a database of yours | A `postgres` credential, and the table |
| **Qdrant Vector Store** | A Qdrant server or Qdrant Cloud | A `qdrantApi` credential |
| **Pinecone Vector Store** | A Pinecone index | A `pineconeApi` credential, and the index |
| **Supabase Vector Store** | A Supabase project | A `supabaseApi` credential, the table and its match function |

### KilasFlow's own database

A document belongs to one tenant and one collection. The *Delete documents* operation
takes the ids that an insert or a search gave you.

On SQLite, a search reads every vector in the collection. On a laptop that took about
0.1 s over 10,000 chunks of 1,536 values, and about 0.4 s over 50,000. It shares the one
connection the server writes with, so many searches slow down the runs. It ranks by
cosine distance.

On PostgreSQL, an index does the work, and you can also choose Euclidean or
inner-product distance. Without the `vector` extension the server starts and logs a
warning, and the node refuses to run until you add it and restart. `/api/v1/ready`
answers `ok` either way.

### A PostgreSQL table of yours

**Postgres PGVector Store** never creates the table or the extension. Create them
yourself:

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

You can change the column names on the node. Match **Distance strategy** to the operator
class of your index, or PostgreSQL will not use it.

### Qdrant

An insert creates the collection if it is not there, ranked by cosine. A Qdrant server
on this host or a private network, such as `http://qdrant:6333`, is refused until its
exact `host:port` is in
[`outbound.allowed_private_endpoints`](/operate/configuration-reference/#outboundallowed_private_endpoints).

### Pinecone and Supabase

Neither node creates anything:

- **Pinecone** needs an index with the dimension of your embeddings model. **Namespace**
  keeps documents apart in it.
- **Supabase** needs a table with `content`, `metadata` and `embedding` columns, and the
  SQL function that ranks its rows. That is `match_documents` from Supabase's LangChain
  guide, unless you name another.

## Coming from n8n

The Simple Vector Store, PGVector, Qdrant, Pinecone and Supabase stores import and
export with their loaders, splitters, embeddings and reranker. A Simple Vector Store
becomes **Vector Store**, which keeps its documents after a restart. The documents are
not part of a workflow, so run the one that fills the store once after an import.
