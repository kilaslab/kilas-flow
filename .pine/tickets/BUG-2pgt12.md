---
id: BUG-2pgt12
title: A pack's node does not come back from its own export, and its credential is not in the report
status: done
priority: medium
created: "2027-01-01T17:46:47Z"
updated: "2027-01-01T17:46:48Z"
---

# Description
Two gaps for a node that n8n does not have and that an export writes under its own type:

1. A node of an installed pack did not come back. Importing the file here made it a placeholder that asked for an npm package, on a server that has the pack.
2. The report did not say that its credential was left out. It says so for every other node.

# Expected
The node comes back as itself where its pack is installed, and the report names the credential.

# Acceptance Criteria
- [x] `TestEveryNodeComesBackFromItsExport` has a pack's node, and failed before
- [x] `TestExportNamesWhatItCannotCarry` looks for the credential, and failed before

# Related Files
- internal/interop/n8n/n8n.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `67ff43ed` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `67ff43ed` — fix(interop): read a pack's node back from its own export
- Files changed (base → working tree):

```
 internal/interop/n8n/n8n_test.go   | 25 +++++++++++++++++++++
 internal/interop/n8n/parameters.go | 46 +++++++++++++++++++++++++++++++++++---
 2 files changed, 68 insertions(+), 3 deletions(-)
```
