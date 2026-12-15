---
id: BUG-ss3wnx
title: 'OpenAI-compatible stream: a cut-off answer passes as a finished one'
status: done
priority: high
labels:
    - ai
    - reliability
created: "2026-12-15T09:45:15Z"
updated: "2026-12-15T09:45:15Z"
---

Found in the v0.2.0 review of the Anthropic adapter (FEAT-ppnetz). The OpenAI-compatible stream (OpenAI, OpenRouter, Ollama, Azure) treated a body that ended before `[DONE]` or a `finish_reason` as a complete reply, so an AI Agent or LLM Chain answered with half a sentence as a success.

# Acceptance Criteria

- [x] A stream that ends with neither `data: [DONE]` nor a `finish_reason` fails with "model stream ended before the answer was complete".
- [x] A stream that ends with either one is complete, so servers that omit `[DONE]` still work; `length` stays a short answer as in the non-streaming path.
- [x] An error frame mid-stream (OpenAI, OpenRouter, string and vLLM shapes) and `finish_reason: error` fail the call with the provider's message.
- [x] A caller cancellation or deadline is reported as such, on this adapter and on Anthropic's.
- [x] The AI Agent and Basic LLM Chain fail the node on a cut-off stream.
