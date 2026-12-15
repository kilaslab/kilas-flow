---
id: FEAT-nq1vsx
title: 'AI tools: Think, Wikipedia, SerpAPI, Code Tool, and an MCP Server Trigger'
status: done
priority: medium
labels:
    - n8n
    - parity
    - ai
parent: EPIC-8rbys7
created: "2026-09-23T01:17:54Z"
updated: "2026-12-15T14:00:00Z"
---

# Description

n8n's most-viewed template (1954, 780K views) uses the SerpAPI tool.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-15). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** SerpAPI appears in 11 templates, Wikipedia in 10, Code Tool in 9, Think Tool in 8, MCP Server Trigger in 8 and Wolfram Alpha in 0. The cluster appears in 4.5% of templates. The canonical n8n "AI agent chat" template (1954, 780K views, the most-viewed template) uses SerpAPI.

# Steps to Reproduce

Import Manual → AI Agent ← OpenAI model + tool X, using real instances: toolThink 2800, toolCode 19000, toolWikipedia 19217, toolSerpApi 1954, plus a docs-derived Wolfram tool. Import MCP Server Trigger 3638 → No Op.

# Expected

Think (a no-op scratchpad tool), Wikipedia and SerpAPI (plain REST) import and run. Code Tool follows NG-1. MCP Server Trigger exposes workflow tools over MCP; KilasFlow already has an MCP server for CLI verbs.

# Actual

Every one is a blocking placeholder. SerpAPI is the sole blocker in 2 of the most-viewed templates.

# Acceptance Criteria
- [x] Think Tool (a no-op scratchpad)
- [x] Wikipedia and SerpAPI tools, with a `serpApi` credential
- [x] Code Tool, once the JS runtime exists
- [x] An MCP Server Trigger that publishes a workflow's attached tools at a per-workflow MCP route

# Implementation Plan

Think Tool is trivial. Wikipedia and SerpAPI are small REST tools with a `serpApi` credential. An MCP Server Trigger can reuse the `mcp serve` plumbing, publishing attached tools at a per-workflow route.

# Progress

- 2026-12-15: Think Tool shipped as `kilasflow.thinkTool` (nodes/think_tool.go), with the n8n `toolThink` mapping both ways, a lightbulb glyph, catalogue docs, and the e2e validation inventories. Wikipedia, SerpAPI, Code Tool and the MCP Server Trigger remain.
- 2026-12-15: Wikipedia Tool shipped as `kilasflow.wikipediaTool` (nodes/wikipedia_tool.go): search plus lead-section extracts through the outbound policy, `language` parameter, n8n `toolWikipedia` mapping both ways. SerpAPI (needs a `serpApi` credential), Code Tool and the MCP Server Trigger remain, so the second criterion is half done.

# Notes

Related (from the audit): none

# Related Files

`results-ai.json` (Think Tool, Code Tool, Wikipedia Tool, SerpAPI Tool, Wolfram Alpha Tool), `results-extra.json` (MCP Server Trigger)

# Attachments

## Progress (2026-12-15)

SerpAPI done: `kilasflow.serpApiTool` and the `serpApi` credential type (field `apiKey`, n8n's), import and export mapping for `@n8n/n8n-nodes-langchain.toolSerpApi`. Answer selection ports LangChain's `SerpAPI` processResponse. Left: Code Tool (the JS runtime `internal/jsrun` exists now, so it is no longer waiting) and the MCP Server Trigger.

## Progress (2026-12-15), Code Tool

Code Tool done: `kilasflow.codeTool` (nodes/code_tool.go). The body runs as a "run once for all items" Code node body over one item `{query}`, through the agent's shared `JSCodeExecutor`, so sandbox, limits, worker pool and egress policy are the Code node's. String or number answers (number via `String()`), anything else is `wrong output type returned`. Optional input schema (`specifyInputSchema`, `schemaType` fromJson/manual) validated with `ai.ValidateValue`. Mapping both ways for `@n8n/n8n-nodes-langchain.toolCode` (export typeVersion 1.1); Python imports with a blocking diagnostic carrying the node's own refusal. Left: the MCP Server Trigger.

## Progress (2026-12-15), MCP Server Trigger

MCP Server Trigger done: `kilasflow.mcpTrigger` (nodes/mcp_trigger.go, internal/webhook/mcp.go). The endpoint is the trigger's webhook binding (`/webhook/<route>`, active workflows only, tenant-scoped opaque route, webhook rate limit and body limit, `require_auth`), speaking Streamable HTTP through `internal/mcp`'s own JSON-RPC handling (new `Server.Answer` and the optional `ToolLister`); no new dependency. Auth none / `bearerAuth` (new in the webhook boundary, `httpBearerAuth.token`) / `headerAuth`. GET answers 405 naming the transport (no legacy SSE). initialize/ping/notifications need no run; each tools/list and tools/call is one execution from the trigger, which builds the tools with `AgentExecutor.toolFrom` and answers through `engine.ResponseEventName`, so the outbound policy and credential scopes are the agent's and a split api+worker deployment answers from the recorded run. The compiler counts a trigger whose inputs all take attachments as a root (`NodeDefinition.AttachmentRoot`). n8n `mcpTrigger` maps both ways (path, authentication; export typeVersion 2; v1/1.1 import notes the SSE transport). Webhooks have no test URL, so neither does this. All criteria done.
