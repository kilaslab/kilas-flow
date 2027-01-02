---
id: BUG-y5e2sf
title: MCP Client Tool drops the files in an answer without a word
status: done
priority: medium
created: "2027-01-01T18:26:07Z"
updated: "2027-01-01T18:26:07Z"
---

# Description

An MCP tool may answer with several blocks. The MCP Client Tool keeps the text ones and drops the rest silently. A file read from a repository arrives as a short text and a resource, so the agent never sees the file and answers without it.

A call that is too slow or too large fails with `context deadline exceeded` or `response is not valid JSON-RPC`.

# Expected

The agent reads the text of a resource, and is told of a part that was left out. The errors name the limit and where to raise it.

# Acceptance Criteria
- [x] Failing test first, then passing: `TestMCPClientToolGivesTheWholeAnswerOrSaysWhatIsMissing`

# Related Files
- nodes/ai.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `5632a311` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `5632a311` — fix(nodes): an MCP answer keeps the files that came with it
