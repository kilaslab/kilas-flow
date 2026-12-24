---
id: BUG-n8xgap
title: 'n8n import and export: settings lost without a line in the report'
status: done
priority: medium
labels:
    - interop
    - nodes
created: "2026-12-24T02:00:00Z"
updated: "2026-12-24T04:50:00Z"
---

# Description

Four reports on the n8n importer and exporter, and what a sweep over the whole catalogue found beside them:

1. A version 1 PostgreSQL or MySQL node with `insert` was said to be lost on import.
2. An Information Extractor with `schemaType: fromJson` was said to lose its schema.
3. The Date & Time node's formatter did not follow Luxon: `ZZZ` gave `WIB`, `X` the letter X.
4. Exports held nulls, a parser without its schema, and Ollama's embeddings as OpenAI's.

# Acceptance Criteria
- [x] Version 1 database nodes import with the same statement, or are reported
- [x] An extractor's example, schema and attributes import, or are reported
- [x] Every token the Date & Time node writes is Luxon's, checked against Luxon
- [x] A format saved with an unquoted ISO `T` keeps its meaning
- [x] No node type of the catalogue exports a null, or loses a filled field that is not in the report
- [x] Every setting of the catalogue, changed alone, is in the exported file or in the report
- [x] An imported Date & Time node works in the zone n8n uses for that operation
- [x] The report names no setting that says what its default says
- [x] A month after January 31 is February 28, in the node and in an expression, and the largest unit of a duration goes first: `TestDatesMoveAsLuxonMovesThem`, `TestTheDateNodeCountsInItsZone`

# Implementation Plan

# Notes

1 and 2 were fixed in main on Dec 23 by a55d097 and 99239aa. What was left: `additionalFields.largeNumbersOutput`, and attributes whose `required` n8n leaves out because it is off.

Expressions had a second table of the same Luxon tokens, which was right while the node's was wrong. `datetime.Token` is the one table now. It lacks the weeks of a locale (`n`, `ii`) and the long zone names (`ZZZZZ`, `tttt`, `TTTT`, `ffff`, `FFFF`), which print as written; an import with one of them says so.

`ZZZZ` is Luxon's in American English, so `GMT+7` for Asia/Jakarta. Whitehorse, Dawson, Hermosillo and Mazatlan give `MST` here and `GMT-7` there; Adak gives `HST` for `HAST`.

The Moment table was checked against moment-timezone 0.6.6 in four zones.

The review of the branch, fixed after it:

- An export writes the version of the node it goes out as (`versionFor`), not the one the node was imported at.
- The Date & Time node here works in UTC when its Timezone is empty, and n8n's in the workflow's zone. The node stays as it is, because a workflow saved in 0.1.0 without a zone would move by its offset. An import writes the zone on the node, or `{{ $now.zoneName }}` when the workflow names none.
- `unwrittenSettings` exports a node again without each changed setting. The same file means that the setting had no part in it, and the report names it. `leftToTheReport` in the test is the list of what n8n has nothing for.
- n8n ignores Duplicate Item in a production run, so an import leaves it off and says so.
- Known from use of n8n and not from its docs, which could not be reached here: that notice on Duplicate Item, GET and POST as the default of a webhook with several methods, and the MCP client's `options.timeout` in milliseconds.
- *Format a Date* of version 2 writes a text or a number in UTC until *Use Workflow Timezone* is on, or in the offset the text names; a `DateTime` keeps the workflow's zone. The import writes that zone on the node (`datetime_zone.go`). The node here converts every date to UTC, so an import whose date comes from another expression has a lossy line on the offset. To write a date in its own offset would change what a saved node without a zone does.
- A calculation of version 1 is ISO text in UTC. A version 1 format without a zone is in the zone of n8n's process, which no file names: the workflow's is written, with a lossy line where the date is one moment everywhere.
- The Date & Time node counts in its zone since this branch, but for UTC: the editor writes UTC on every new node, so that one counts in the date's own offset as in 0.1.0.
- A trigger's *Only run when* stored as a text stays in the report, because the trigger refuses every event with one.
- Left: a Wait until a date and a wait's Limit at are still read in UTC when they have no offset.

# Related Files
internal/interop/n8n/unwritten_settings.go, internal/interop/n8n/datetime_zone.go, nodes/datetime.go, internal/datetime/format.go, internal/expression/luxon.go, internal/interop/n8n/moment_tokens.go, internal/interop/n8n/ai_exports.go, internal/interop/n8n/sql_columns.go, internal/interop/n8n/parameters.go, nodes/error_workflow.go

# Attachments

## Progress

Evidence (2026-12-24): `TestFormatIsLuxons` (14 zones, 8 instants, the Luxon of the Code node), `TestAMomentFormatWritesWhatMomentWrote`, `TestDateTimeFormatsKeepN8nsDefault`, `TestDateTimeKeepsN8nsNamesAndDefaults`, `TestDateTimeVersionOneKeepsItsZone`, `TestAVersionOneDatabaseNodeKeepsItsAdditionalFields`, `TestAnExtractorsOptionalAttributesAreReported`, `TestStopAndErrorCrossesBothWays`, `TestAnExportIsTheNodeN8nHasForIt`, and `TestNoExportLosesAFieldInSilence` over every node type of the catalogue. After the review: `TestNoExportLosesAChangedSettingInSilence`, `TestAnExportAsAnotherNodeHasAVersionOfThatNode`, `TestAMomentFormatKeepsItsTokensApart`, `TestALongMomentFormatIsReadOnce`, `TestMissingTokensAreTheOnesThatDiffer`, `TestADateTimeImportWorksInTheWorkflowsZone`, `TestADateTimeExportSaysItsDefaultsAndItsZone`, `TestTheDateNodeReadsTheWorkflowsZoneFromAnExpression`, `TestAnExportedErrorObjectIsJSONOnceComputed` and `TestAnImportKeepsTheSettingsItLost`. After the second review: `TestTheDateNodeCountsInItsZone`, `TestAFormattedDatesZoneIsN8ns`, `TestDateTimeVersionOneWithoutAZone`, `TestAnExportReportsNoSettingThatIsNoLoss`, `TestAnExportSaysTheModeOfASignIn`, `TestValuesThatAreNotOneJSONListAreReported` and `TestAnExportLeavesTheWorkflowAsItWas`; and on a real binary, a webhook through six imported date steps in Asia/Jakarta with a date in `Z`, one with `+07:00` and one without an offset. A real binary in the default zone Asia/Jakarta gave the start of the local day for a Get Current Date without time. `make corpus-check` passes on the 38 pinned fixtures with its baseline as it was. The template corpus could not be fetched here (api.n8n.io was not reachable). A real binary: version 1 insert, update and query imported, activated and run against PostgreSQL 16 over a webhook, and the exports read back over the API.
