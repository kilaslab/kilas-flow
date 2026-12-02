---
id: FEAT-ky75b5
title: 'AI logs view: each model call (messages, response, tokens, latency) and tool call (input, output, duration)'
status: done
priority: high
labels:
    - ai
    - observability
    - executions
parent: EPIC-8rbys7
created: "2026-09-23T01:56:13Z"
updated: "2026-12-02T18:15:42Z"
---

# Description

The only record of an agent's loop is `intermediateSteps` in its output JSON. Per-call data exists as ai.* events, but it is neither persisted nor shown. This depends on the ai.* SSE naming fix (BUG-z0s4zg).

Found by the 2026-09-23 n8n-parity and UX audit (source reports: ux-debug; finding ids: UXD-17). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** The Logs panel under the canvas shows the agent's tree of LLM calls and tool calls, each with input messages, output, token usage and duration. Clicking the chat model sub-node shows each call's prompt and response.

# Steps to Reproduce

1. Open exec_01a0cbc4-134f-791c-86eb-4b354917f44f (`[ai-ollama] case2 agent + calculator`). 2. Click `Ollama gemma4`, `Calculator` and `AI Agent`.

# Expected

A logs panel, or an inspector tab, listing each model call with messages, response, tokens and latency, and each tool call with input, output and duration, available both live and after the run.

# Actual

The model node shows `{"$ai":{"baseUrl":"http://127.0.0.1:11434/v1","kind":"model","model":"gemma4:12b-mlx","stream":true}}` and `0 ms`, which is a config descriptor, not the calls. The only record of the loop is the agent's `intermediateSteps` and `usage` in its output JSON. Per-call data exists as `ai.model.started/completed`, `ai.tool.started/completed` and `ai.model.delta` events, but it is not persisted or shown anywhere (see UXD-18).

# Acceptance Criteria
- [x] ai.* events, or a structured call log, are persisted on the agent's node run
- [x] A logs panel under the canvas (live and replay) lists the model and tool calls as a tree, with inputs, outputs, tokens and durations
- [x] Clicking the chat model sub-node shows its calls, not its config descriptor

# Implementation Plan

Persist the ai.* events (or a structured call log) on the agent's node run and render them as a timeline under the replay canvas.

# Notes

Progress, 2026-12-03 (branch `work-ai-logs`):

- Each `ai.*` event carries one half of a call-log entry (`call`). The runner folds them into a bounded log on the node run: `execution_node_runs.ai_log`, migration 000037, served as `aiLog` on the node run resource. Types and bounds are in `internal/ai/calllog.go`.
- Bounds: 8 KiB per text field, 64 KiB per half of a call, 512 KiB of content and 1,000 calls per node run. A cut field is named in `truncated` with its original size.
- Secrets: the recorder scrubs with the node's resolved secret values before cutting (`engine.Request.ScrubSecrets`), and the runner scrubs each event and the stored log again. Tested with a key planted in a prompt variable and in a tool input (`TestAnAgentsCallLogIsKeptOnItsNodeRunWithoutTheSecretsItSaw`).
- UI: `ai-logs-panel.svelte` under the canvas on the execution page and in the editor, fed by one keyed `AiLog` store. A chat model or tool sub-node shows the calls made through it.
- Left open: the specialised chains in `nodes/ai_chains.go` pass no recorder and keep no log. A model call made by the OpenAI app node is not logged either.

Related (from the audit): none

# Related Files

`$SP/agents/ux-debug/ai-01-agent-exec.png`, `ai-02-model-node.png`, `cli/get_ai.json`, `cli/trace_ai.json`.

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-12-02.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `7f79c67a` — FEAT-ky75b5: the call detail uses the size token now that it resolves as a length
  - `d24a4cd2` — merge: AI call log on the node run and a logs panel under the canvas (FEAT-ky75b5)
  - `18008ddb` — FEAT-ky75b5: e2e for the AI logs panel, docs, changelog and review fixes
  - `ec1c129a` — merge: feat/owner-sweep-2026-12-02 into work-ai-logs (FEAT-ky75b5)
  - `f8ee6b22` — FEAT-ky75b5: AI logs panel under the canvas and calls on the chat model sub-node
  - `ff87e5f4` — FEAT-ky75b5: keep an AI node's model and tool calls on its node run
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
- Files changed (base → working tree):

```
 .dockerignore                     |    1 +
 .env.example                      |    8 +-
 .gitattributes                    |    1 +
 .github/assets/editor.png         |  Bin 0 -> 119127 bytes
 .github/workflows/ci.yml          |  125 +++-
 .github/workflows/code-corpus.yml |   54 ++
 .gitignore                        |   10 +
 .pine/MEMORY.md                   |    5 +
 .pine/memory/code-node.md         |   30 +-
 .pine/memory/docs.md              |    5 +-
 .pine/memory/e2e.md               |    6 +-
 .pine/memory/licensing.md         |   16 +-
 .pine/memory/n8n-reference.md     |   11 +-
 .pine/memory/persistence.md       |    7 +-
 .pine/memory/testing.md           |    4 +-
 .pine/memory/web-editor.md        |    7 +-
 .pine/roadmap.md                  |    8 +-
 .pine/tickets/BUG-0592hz.md       |   62 ++
 .pine/tickets/BUG-0bzsa1.md       |  464 +++++++++++++++
 .pine/tickets/BUG-0grt9g.md       |  427 +++++++++++++
 .pine/tickets/BUG-0xv7bg.md       |   68 +++
 .pine/tickets/BUG-14gp8r.md       |  198 +++++++
 .pine/tickets/BUG-15st2k.md       |  198 +++++++
 .pine/tickets/BUG-1vh6k6.md       |   51 ++
 .pine/tickets/BUG-2d1pdx.md       |   49 ++
 .pine/tickets/BUG-2eryxn.md       |   95 +++
 .pine/tickets/BUG-2mes2k.md       |   83 +++
 .pine/tickets/BUG-2n4rfz.md       |   58 ++
 .pine/tickets/BUG-2vcwjf.md       |  126 ++++
 .pine/tickets/BUG-2xrz6c.md       |   51 ++
 .pine/tickets/BUG-2z8geh.md       |  136 +++++
 .pine/tickets/BUG-3k12ky.md       |  187 ++++++
 .pine/tickets/BUG-3mem9s.md       |  105 ++++
 .pine/tickets/BUG-3qxx0j.md       |   70 +++
 .pine/tickets/BUG-46g75c.md       |  219 +++++++
 .pine/tickets/BUG-49vf3j.md       |  428 ++++++++++++++
 .pine/tickets/BUG-4ch186.md       |   85 +++
 .pine/tickets/BUG-548bk9.md       |  179 ++++++
 .pine/tickets/BUG-56qqgx.md       |   88 +++
 .pine/tickets/BUG-5bgx5c.md       |   81 +++
 .pine/tickets/BUG-5dn8hr.md       |   39 ++
 .pine/tickets/BUG-5fhcx7.md       |   50 ++
 .pine/tickets/BUG-5xkexq.md       |   63 ++
 .pine/tickets/BUG-605n21.md       |  154 +++++
 .pine/tickets/BUG-66fhea.md       |  112 ++++
 .pine/tickets/BUG-6d6wbg.md       |  115 ++++
 .pine/tickets/BUG-6gkd12.md       | 1183 +++++++++++++++++++++++++++++++++++++
 .pine/tickets/BUG-719gaz.md       |  117 ++++
 .pine/tickets/BUG-745mh2.md       |   60 ++
 .pine/tickets/BUG-8xz9t1.md       |  511 ++++++++++++++++
 ...
 1822 files changed, 312596 insertions(+), 10081 deletions(-)
```
