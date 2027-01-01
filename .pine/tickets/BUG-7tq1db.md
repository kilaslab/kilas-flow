---
id: BUG-7tq1db
title: An n8n import empties a pinned item and mixes up two nodes of one ID
status: done
priority: medium
created: "2027-01-01T17:42:34Z"
updated: "2027-01-01T17:42:36Z"
---

# Description
Two things in an n8n file that did not survive the import:

1. Pinned data whose items have no `json` around them, as n8n's editor takes them: each came in as an empty item and the report said nothing. A test run then went on with empty items. The report also did not name a pinned item whose file was left behind.
2. Two nodes with the same ID. n8n connects nodes by name, so such a file works there. Here the edges of both went to one node, and the import was refused for a loop or a repeated ID.

# Expected
Such a pinned item is the item itself, and the report names each node whose pinned file was not carried. A repeated ID gets a new one and the edges stay as in the file.

# Acceptance Criteria
- [x] `TestPinDataSurvivesImportAndExport` has both pins, and failed before
- [x] `TestImportGivesARepeatedNodeIDANewOne` failed before

# Related Files
- internal/interop/n8n/n8n.go
- docs/src/content/docs/guides/n8n-migration.md

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `d7627d79` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `2cdcad36` — fix(interop): keep a plain pinned item and a repeated node ID
- Files changed (base → working tree):

```
 docs/src/content/docs/guides/n8n-migration.md   |  2 +-
 internal/interop/n8n/n8n.go                     | 43 +++++++++++++++++--------
 internal/interop/n8n/n8n_test.go                | 35 ++++++++++++++++++++
 internal/interop/n8n/roundtrip_fidelity_test.go | 29 +++++++++++++++++
 4 files changed, 94 insertions(+), 15 deletions(-)
```
