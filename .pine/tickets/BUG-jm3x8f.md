---
id: BUG-jm3x8f
title: Chat Memory Manager loses a conversation or a message, and memory sizes are replaced
status: done
priority: medium
created: "2027-01-01T17:19:10Z"
updated: "2027-01-01T17:19:11Z"
---

# Description

1. Chat Memory Manager, *Insert messages* with *Override all messages*: the conversation was cleared first. A message type that is unknown failed the step with the conversation gone; a message whose expression resolved to nothing was stored as the whole conversation, in a run that succeeded.
2. *Get many messages* with *Simplify output*: two messages of one kind in a row share a key, so the first was lost. `q1, q2, a2` came back as `{human: q2}, {ai: a2}`.
3. *Last N* with a count that is no number deleted nothing, and the run succeeded. An unknown delete mode meant *Last N*.
4. Simple Memory: Maximum messages 0 or a text meant 40, and 1 kept an answer without its question; Maximum age 0 or under one minute meant a day, and a very large one overflowed to any other age. Redis Chat Memory: a time to live under one second kept the conversation for ever. Postgres and Redis: a Context window length of 0 written as text meant 5.

# Expected

1. The messages are read and checked before anything is cleared; the error names the message.
2. Each of the two gets its own object.
3. and 4. Refused at save and activation, naming the field (`ValidateNew`, so a version that is active goes on as it did). A count that an expression makes no number fails the step.

# Acceptance Criteria
- [x] Failing tests first, then passing: `TestChatMemoryManagerRefusals`, `TestExternalChatMemoryValidation`

# Related Files
- nodes/chat_memory.go
- nodes/parameter_bounds.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `fdce6f3b` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `fdce6f3b` — fix(nodes): the Chat Memory Manager keeps the conversation it cannot replace
