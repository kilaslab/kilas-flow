---
id: BUG-c4v7mq
title: Imported OpenAI and Gemini steps run as they did, and media steps take more files
status: done
priority: high
labels:
    - ai
    - import
created: "2027-01-02T01:55:00Z"
updated: "2027-01-02T02:55:00Z"
---

# Description

A Gemini step brought over from n8n lost its system message and limits, and the steps after it found no answer. An OpenAI message of n8n's version 2 did not import at all. Smaller faults were next to them: several pictures of one item, recordings as mp4 or webm, an answer stopped by Gemini's filter that looked like an empty one, and an embeddings insert that ended with one broken connection.

# Acceptance Criteria
- [x] A Gemini message keeps its settings, and its answer stands where the next steps read it
- [x] An OpenAI message of version 2 imports with its JSON schema and reasoning effort, or says why it can't run
- [x] Analyze image takes several pictures of one item, and transcription takes mp4, webm and ogg
- [x] An answer that Gemini stopped is an error with its reason
- [x] Embeddings are asked for again when the connection breaks
- [x] What an import can't carry is named in its report
