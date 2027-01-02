---
id: BUG-9t5r0v
title: AI Agent pays for repairs of an answer the token limit cut, and runs half a tool call
status: done
priority: medium
created: "2027-01-01T17:06:58Z"
updated: "2027-01-01T17:06:59Z"
---

# Description

The AI Agent treated an answer that the model's token limit cut (finish reason `length` or `max_tokens`) as bad JSON.

1. With a Structured Output Parser it asked for a repair with the same limit, paid for up to two more calls, and failed with "output did not match the required format".
2. A tool call cut before its arguments began ran the tool with no arguments at all.
3. A tool call cut inside its arguments was asked for again until Maximum iterations, and the run ended as a success with "Agent stopped due to max iterations".

Cause: `internal/ai/loop.go` never read the finish reason; the structured chains did (`nodes/ai.go`).

# Expected

1. The run fails after the first call and names the limit and the model's Maximum number of tokens option.
2. and 3. The cut call does not run and the model is told why. When the next turn is cut too, the run fails, naming the setting.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestAnAnswerCutAtTheTokenLimitIsNotRepaired`, `TestAToolCallCutAtTheTokenLimitDoesNotRun`
- [x] The chains and the agent share the check and the message

# Related Files
- internal/ai/loop.go
- internal/ai/agent.go
- nodes/ai.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `71172514` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `71172514` — fix(ai): an agent's answer cut at the token limit is not repaired
