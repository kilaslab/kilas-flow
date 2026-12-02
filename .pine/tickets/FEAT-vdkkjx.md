---
id: FEAT-vdkkjx
title: 'AI call log coverage: specialised chains, the OpenAI node, and suspend checkpoints'
status: todo
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T18:26:30Z"
updated: "2026-12-02T18:26:30Z"
---

# Description

Left over from FEAT-ky75b5 (merged 2026-12-03). The AI call log covers the Agent and Basic LLM Chain nodes.

# Acceptance Criteria
- [ ] The five specialised chains in `nodes/ai_chains.go` record their model calls in the node run's call log
- [ ] The OpenAI app node's model call is recorded
- [ ] A test exercises the call log across a per-item suspend checkpoint
- [ ] Two calls to the same model are told apart in the tree by more than their order
