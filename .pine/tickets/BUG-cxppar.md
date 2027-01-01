---
id: BUG-cxppar
title: A connection listed twice in an n8n export keeps the import from running
status: todo
priority: medium
created: "2027-01-01T20:24:05Z"
updated: "2027-01-01T20:24:05Z"
---

# Description

n8n runs a step once for each line, also for two equal ones. The import kept both, and the workflow was refused as having duplicate connections.

# Decision

One is kept and the report says that the step runs once.

# Acceptance Criteria

- [x] `TestImportKeepsOneOfTwoEqualConnections`

# Related Files
- internal/interop/n8n/n8n.go
