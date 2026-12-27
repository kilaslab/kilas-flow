---
id: BUG-a7hq3k
title: AI, chat and app nodes against stand-ins of their services, before 0.2.0
status: done
priority: high
labels:
    - ai
    - chat
    - integrations
created: "2026-12-26T13:30:00Z"
updated: "2026-12-26T15:30:00Z"
---

# Description

The AI nodes, the chat and the app nodes were run against servers that answer the way the real services and their compatible copies do: odd tool calls, a refusal in the middle of a batch, pages of results, letters outside ASCII, runs that overlap. What gave a wrong result or stopped a workflow that should run is fixed.

# Acceptance Criteria
- [x] A calculation nested too deep fails its step with a plain error: `calculator_depth_internal_test.go`
- [x] Tool calls without an id, without an index or with a provider's own fields reach the tool and go back whole: `openai_toolcalls_test.go`
- [x] An error or an answer in parts inside a 200, and an answer in a code fence with words around it, are read: `openai_shapes_test.go`, `outputschema_test.go`
- [x] Expressions in chat models and vector stores are read for each item: `model_expressions_test.go`, `vectorstore_expressions_test.go`
- [x] A long document can be embedded, and a chunk repeats its overlap once: `pgvector_test.go`, `rag_splitters_test.go`
- [x] The classifier's fallback is for texts that fit no category, not for a model that is down: `ai_chains_test.go`
- [x] The MCP client lists every page of tools: `ai_mcp_test.go`
- [x] A chat shows the agent's own last answer, nothing for an empty one, and takes a picture with no text: `chat_internal_test.go`, `loop_openai_test.go`, `picture_prompt_test.go`
- [x] Runs that append to one sheet or workbook at the same time keep each other's rows: `google_sheets_write_test.go`, `microsoft_excel_test.go`
- [x] A rate limit in the middle of a batch is waited out: `rate_limit_test.go`, `internal/toomany`
- [x] Slack, Outlook, WordPress, Google Drive and mail: `slack_test.go`, `microsoft_outlook_test.go`, `wordpress_test.go`, `google_drive_shared_test.go`, `email_test.go`

# Notes

- Two servers that append to one sheet at the same time can still overwrite a row: the queue of writers is in one process.
- Documents that went into a store while its Collection held an expression are in a collection named after the expression's source. They have to be loaded again.
- Left as it is: Gmail and Drive searches that find nothing hand on one empty item, and the Information Extractor asks for every attribute.
