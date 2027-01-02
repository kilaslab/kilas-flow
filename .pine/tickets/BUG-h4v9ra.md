---
id: BUG-h4v9ra
title: Imports, a lost key, text switches and links in the embed do not do what they say
status: done
priority: medium
labels:
    - api
    - cli
    - embed
created: "2027-01-01T08:45:00Z"
updated: "2027-01-01T08:45:00Z"
---

# Description

Six things from the bug hunts:

- An n8n export with more than 1 MiB of pinned data was refused.
- `workflow import --dir` stopped at the first broken file.
- The usage of a tenant that does not exist answered zeros.
- A credential whose encryption key is lost could only be deleted and made again, and every workflow changed.
- A switch that holds the text "true" or "false" counted as not set in Edit Fields and HTTP Request.
- A link in an embedded editor or chat opened nothing.

# Decision

Pinned data is taken out of a file only when the request would be larger than the API reads.

An update that brings every secret replaces an unreadable credential under its id. Tokens of a finished Connect are not asked for: nobody can type them, so it has to be connected again.

Steps saved before 0.2.0 that hold a text in such a switch keep their results, behind "Results as before 0.2.0".

`allowPopups` of the SDK is off by default, so an update of the package never lets the frame open windows that it could not open before.

# Acceptance Criteria
- [x] `large-pins.test.ts`, `TestWorkflowImportLeavesOutPinsTooLargeToSend`, `TestImportReportsPinsLeftOutOfALargeFile`
- [x] `TestWorkflowImportGoesOnAfterABrokenFile`
- [x] `TestUsageOfAnUnknownTenantIsNotFound`
- [x] `TestACredentialOfALostKeyIsSavedAgainWithEverySecret`
- [x] `TestASwitchWrittenAsTextIsWhatItSays`, `TestOnlyAStepWithATextInASwitchKeepsItsOldResults`
- [x] `browser.test.ts` of `sdk/` and the tests of the three wrappers

# Related Files
web/src/lib/workflow-editor/large-pins.ts
internal/cli/verbs_workflow.go
internal/api/handlers/usage.go
internal/repository/credentials.go
internal/workflow/old_results.go
nodes/executors.go
nodes/http.go
sdk/src/browser.ts
