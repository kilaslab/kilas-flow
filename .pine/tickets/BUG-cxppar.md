---
id: BUG-cxppar
title: A connection listed twice in an n8n export keeps the import from running
status: done
priority: medium
created: "2027-01-01T20:24:05Z"
updated: "2027-01-01T20:34:32Z"
---

# Description

n8n runs a step once for each line, also for two equal ones. The import kept both, and the workflow was refused as having duplicate connections.

# Decision

One is kept and the report says that the step runs once.

# Acceptance Criteria

- [x] `TestImportKeepsOneOfTwoEqualConnections`

# Related Files
- internal/interop/n8n/n8n.go

## Work Evidence

Recorded from commits by `pine close --evidence --commit` on 2027-01-01.

- Commits (1):
  - `df5b5409` — fix(n8n): a connection listed twice is imported once
- Files changed:

```
df5b5409d fix(n8n): a connection listed twice is imported once

 .pine/tickets/BUG-cxppar.md                   | 23 +++++++++++++++++++++++
 internal/interop/n8n/connection_order_test.go | 20 ++++++++++++++++++++
 internal/interop/n8n/n8n.go                   | 21 ++++++++++++++++-----
 3 files changed, 59 insertions(+), 5 deletions(-)
```
