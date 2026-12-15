---
id: BUG-iul6f5
title: MCP Server Trigger sends a failed tool's internal error text to the MCP client
status: done
priority: high
labels:
    - security
    - mcp
    - webhook
parent: FEAT-nq1vsx
created: "2026-12-15T10:15:01Z"
updated: "2026-12-15T10:15:01Z"
---

# Description

Found in the review of PR #149 (FEAT-nq1vsx). When a tool published by an MCP Server Trigger failed, the trigger answered the MCP client with the tool's own error text, `mcp.Text(err.Error(), true)`. The caller is whoever holds the endpoint URL (the endpoint can be unauthenticated) or a bearer token the owner handed out, and that text was written for the owner. An HTTP tool calling an internal API that answered 500 sent the client `node "Charges API": request failed with status 500 (GET http://<internal host>): {"error":"credential cred_… rejected by postgres://billing-db.internal:5432/ledger","api_key":"sk_live_…"}`: the node name, the internal host, and the upstream's body with a credential id and a key. A Code Tool's thrown error, an outbound-policy refusal (which names the refused address), and credential, data table and sub-workflow failures went the same way. The text was not kept anywhere else, so the owner's record was the answer itself.

n8n's MCP Server Trigger returns the error message to the client as the tool result's text (from knowledge of its behaviour, not verified against its source). An embeddable multi-tenant server cannot.

# Acceptance Criteria
- [x] A tool that runs and fails is answered `isError: true` with only `The tool failed. Reference: <execution id>` (`nodes.MCPToolFailed`).
- [x] The full failure, the caller's arguments and the tool's source node are kept in the trigger run's AI call log (scrubbed of resolved secrets by the runner like an agent's), and successful calls are logged too.
- [x] A tool's own answer still reaches the caller unchanged; that is the deliberate channel. The codebase has no "public error" concept to reuse (webhooks answer "Error in workflow" and say what they mean through Respond to Webhook), so none was invented.
- [x] Arguments are validated against the schema `tools/list` published before the tool runs; a mismatch is a tool error in that schema's terms, never the tool's own validation text.
- [x] Workflow failure, no answer, unreadable answer and timeout keep their generic JSON-RPC internal errors and add `(reference: <execution id>)`.
- [x] A refused credential at an MCP endpoint is `401 Authentication failed.` for no credential and a wrong one, in bearer and header mode alike; an inactive route answers exactly as an unknown one (404).
- [x] Protocol errors (parse, invalid request, unknown tool, method not found) are unchanged.
- [x] Tests fail on the old behaviour and pass on the new; docs and CHANGELOG updated.

## Fix (2026-12-15)

- `nodes/mcp_trigger.go`: `mcpToolCall` validates arguments with `ai.ValidateValue` against `mcpToolOf(definition).InputSchema`, invokes the tool, records `ai.tool.started` / `ai.tool.failed` / `ai.tool.completed` events with a `CallRecorder` (so the runner stores them in the run's `AILog`), and answers a failure with `mcpToolFailure(request.Execution.ID)`.
- `internal/webhook/mcp.go`: `runMCP` returns the execution id with the answer; every error after queueing is wrapped `(reference: <id>)`. `mcpAuthenticationFailed` is the 401 detail for MCP bindings (`internal/webhook/webhook.go`, `admit`).
- 401 versus 404 is kept apart on purpose: the route is a 128-bit capability, so the difference only tells someone already holding it that a credential is needed, and an MCP client needs a 401 to know that.
- Tests: `nodes/mcp_trigger_run_test.go` (`TestAFailedMCPToolTellsTheCallerNothingInternal`, `TestAnMCPToolsOwnAnswerReachesTheCallerUnchanged`, `TestMCPArgumentErrorsSayOnlyWhatTheSchemaPublishes`, updated refusal and throwing cases); `internal/webhook/mcp_test.go` (`TestAFailedMCPToolLeaksNothingToTheClient` end to end through a real HTTP tool and upstream, `TestMCPAuthenticationRefusalsSayTheSameThing`, updated generic failure).
- Not changed: tool calls a tool makes inside itself (a model call from a vector-store answer tool) are not nested under the MCP call in the log, because the call-scope helper is internal to `internal/ai`; the stdio `kilasflow mcp serve` server is the operator's own and keeps its messages.
