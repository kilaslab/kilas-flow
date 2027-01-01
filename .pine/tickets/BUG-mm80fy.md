---
id: BUG-mm80fy
title: Settings that an n8n export loses without a line in its report
status: done
priority: medium
created: "2027-01-01T17:39:50Z"
updated: "2027-01-01T17:39:51Z"
---

# Description
An export left these out or changed them, and its report said nothing:

1. An expression in a number of a chat model (temperature, token limit, timeout and so on), and in the limit of the Vector Store Retriever and the Vector Store Tool. The report's own check missed them, as it took the value for n8n's default.
2. A condition written by field name in a rule of a Switch or a Model Selector. It went out as a rule without a condition.
3. "Off" for three settings of a YouTube video update, which n8n sends only when they are on.
4. The Text Classifier's fallback category and the Q&A chain's context field, which n8n does not have.

# Expected
1 and 2 are in the file. 3 and 4 are in the report.

# Acceptance Criteria
- [x] `TestNoExportLosesAChangedSettingInSilence` tries an expression in every text and number: failed for 25 settings before
- [x] `TestExportedConditionsAreOnesN8nRuns`, `TestYouTubeExportWritesN8NsShape`, `TestImportCarriesTheClassifiersOtherBranch`: each has the case, and failed before

# Related Files
- internal/interop/n8n/parameters.go
- internal/interop/n8n/unwritten_settings.go
- internal/interop/n8n/vectorstore.go
- internal/interop/n8n/model_providers.go
- internal/interop/n8n/youtube.go

## Work Evidence

Closed by `pine close --evidence` on 2027-01-01.

- Base: `282cb5b5` (last commit at or before ticket created 2027-01-01)
- Commits (1):
  - `282cb5b5` — fix(n8n): an export writes or names the settings it lost in silence
