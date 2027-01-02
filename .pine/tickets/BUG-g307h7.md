---
id: BUG-g307h7
title: The image messages of an n8n LLM chain are lost on import and on export
status: done
priority: medium
created: "2027-01-01T17:30:02Z"
updated: "2027-01-01T17:30:04Z"
---

# Description
The Basic LLM Chain takes image rows among its chat messages, as n8n's does and under the same names. The importer still dropped them ("does not implement"), so the model answered without the picture. The exporter wrote them as rows with an empty text and said nothing.

# Expected
Image rows cross both ways. The detail level, which the chain has no setting for, is named in the import report.

# Acceptance Criteria
- [x] `TestChainRolesAreTranslated` has a row with an address and one with a file: failed before

# Related Files
- internal/interop/n8n/parameters.go
- internal/interop/n8n/importer_tail_test.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `24c334d0` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `b2591f62` — fix(n8n): the image messages of an LLM chain cross both ways
- Files changed (base → working tree):

```
 internal/interop/n8n/importer_tail_test.go | 32 +++++++++++++--
 internal/interop/n8n/parameters.go         | 63 +++++++++++++++++++++---------
 2 files changed, 73 insertions(+), 22 deletions(-)
```
