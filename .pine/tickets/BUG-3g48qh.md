---
id: BUG-3g48qh
title: An embeddings timeout does not say what to change
status: done
priority: medium
created: "2027-01-01T17:10:38Z"
updated: "2027-01-01T17:10:40Z"
---

# Description

1. An embeddings request that ran out of its 60 seconds failed with `Post "https://...": context deadline exceeded`: not how many texts it carried, nor which setting to change.
2. The Embeddings node's Timeout was checked only in a run, and only when the node is a step. Attached to a vector store, 0 or less became 60 seconds without a word. The same for Azure's Timeout of 0 and a negative Dimensions, and for Bedrock's Max retries above 10.

Cause: `embed` and `embedWithProvider` passed the transport's error on; the node definitions had no check of these numbers.

# Expected

1. "... did not answer a request with 200 texts within 1m0s (raise the embeddings node's Timeout, or make the text splitter's Chunk size smaller)", naming only options the node has.
2. Refused at save and activation, naming the field. A version that is active already goes on (`ValidateNew`).

# Acceptance Criteria
- [x] Failing test first, then passing: `TestAnEmbeddingsTimeoutNamesWhatToChange`
- [x] `TestEmbeddingsSettingsAreCheckedWhenSaved`

# Related Files
- nodes/pgvector.go
- nodes/embeddings_native.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `cc078ad5` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `190d77ef` — fix(nodes): an embeddings timeout names the batch and the setting to change
- Files changed (base → working tree):

```
 nodes/embeddings_native.go        | 64 ++++++++++++++++++++++++++++++-
 nodes/embeddings_settings_test.go | 81 +++++++++++++++++++++++++++++++++++++++
 nodes/pgvector.go                 | 37 +++++++++++++++++-
 3 files changed, 179 insertions(+), 3 deletions(-)
```
