---
id: BUG-968vwp
title: Memory nodes named in another script share a conversation
status: done
priority: medium
created: "2027-01-01T20:24:05Z"
updated: "2027-01-01T20:34:32Z"
---

# Description

The session key of a memory node on *Connected Chat Trigger* ends in the name of the node, with each letter outside a to z, 0 to 9, _ and - as an underscore. Two nodes named in Japanese, Arabic or Russian with names of one length had the same key, so two agents read each other's conversation.

# Decision

Such a name brings a digest of itself. A name in Latin letters stays as it is, so its conversations stay where they are. A node saved with 0.1.0 keeps its key.

# Acceptance Criteria

- [x] `TestMemoryNodesNamedInAnotherScriptKeepApart`

# Related Files
- nodes/ai.go

## Work Evidence

Recorded from commits by `pine close --evidence --commit` on 2027-01-01.

- Commits (1):
  - `27934673` — fix(nodes): memory nodes named in another script keep apart
- Files changed:

```
279346737 fix(nodes): memory nodes named in another script keep apart

 .pine/tickets/BUG-968vwp.md | 23 +++++++++++++++++++++++
 nodes/ai.go                 | 16 ++++++++++++++++
 nodes/ai_test.go            | 23 +++++++++++++++++++++++
 nodes/chat_memory.go        |  3 ++-
 4 files changed, 64 insertions(+), 1 deletion(-)
```
