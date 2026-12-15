---
id: FEAT-vdkkjx
title: 'AI call log coverage: specialised chains, the OpenAI node, and suspend checkpoints'
status: done
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T18:26:30Z"
updated: "2026-12-15T05:00:00Z"
---

# Description

Left over from FEAT-ky75b5 (merged 2026-12-03). The AI call log covers the Agent and Basic LLM Chain nodes.

# Acceptance Criteria
- [x] The five specialised chains in `nodes/ai_chains.go` record their model calls in the node run's call log
- [x] The OpenAI app node's model call is recorded
- [x] A test exercises the call log across a per-item suspend checkpoint
- [x] Two calls to the same model are told apart in the tree by more than their order

# Notes

Progress (2026-12-15), branch `feat/ai-call-log-chains`:

- Chains: each of the five chains in `nodes/ai_chains.go` starts a call recorder (`chainCallLog`) and passes it to `ChainExecutor.completeChainItem`, the Basic LLM Chain's own loop, with `BeginItem` per item. The batch summary is one call filed under item 0. Test: `TestEveryRootChainKeepsItsModelCallsInTheCallLog` (nodes/ai_call_log_coverage_test.go).
- OpenAI app node: `AppModelExecutor.complete` records each completion (message and image-analyze operations) for the OpenAI and Google Gemini app nodes. Audio transcription is a multipart request, not a chat call, and stays unlogged; its provider reports no tokens. Test: `TestTheOpenAINodeKeepsItsModelCallInTheCallLog`.
- Suspend checkpoint: `TestAPerItemAINodesCallLogSurvivesItsSuspendCheckpoint` (internal/engine/per_item_suspend_test.go) checks the calls made before a per-item wait are in the checkpoint's `partial.aiLog` and on the row written at the resume, beside the calls made after it.
- Telling calls apart: `ai.CallEntry` gains `purpose` (`step` for an agent turn, `answer`, `repair` for a chain's schema repair), served on the API (`AICall.purpose`) and in the generated web and SDK clients. The AI logs tree tags an agent's turns ("Step n") and a chain's repairs ("Repair n") through `callTag` in `web/src/lib/workflow-editor/ai-log.svelte.ts`. A per-item run (onError continue) invokes the node with one item, so every call used to say item 0; the runner's capture now moves each call to its item's position, in the stored row and in the live event (`rebaseCallItems` in internal/engine/runner.go). Test: `TestAPerItemAINodeNamesEachCallsOwnItem`.
- Usage: `TestAChainsAndTheOpenAINodesTokensReachTheUsageLedger` (internal/engine/ai_usage_test.go) runs a Sentiment Analysis chain and the OpenAI node through the worker with sqlite and reads the tokens back from the usage ledger. Before this change both nodes metered nothing.
- Not covered: the alternative agent runtime in `internal/ai/maf` records no call log. Nothing in `cmd/` or `internal/` wires it into the server today, so it meters nothing either way; left untouched.
