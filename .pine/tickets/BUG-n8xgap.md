---
id: BUG-n8xgap
title: 'n8n import and export: settings lost without a line in the report'
status: done
priority: medium
labels:
    - interop
    - nodes
created: "2026-12-24T02:00:00Z"
updated: "2026-12-24T02:40:00Z"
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

# Implementation Plan

# Notes

1 and 2 were fixed in main on Dec 23 by a55d097 and 99239aa. What was left: `additionalFields.largeNumbersOutput`, and attributes whose `required` n8n leaves out because it is off.

Expressions had a second table of the same Luxon tokens, which was right while the node's was wrong. `datetime.Token` is the one table now. It lacks the weeks of a locale (`n`, `ii`) and the long zone names (`ZZZZZ`, `tttt`, `TTTT`, `ffff`, `FFFF`), which print as written.

`ZZZZ` is Luxon's in American English, so `GMT+7` for Asia/Jakarta. Whitehorse, Dawson, Hermosillo and Mazatlan give `MST` here and `GMT-7` there; Adak gives `HST` for `HAST`.

The Moment table was checked against moment-timezone 0.6.6 in four zones.

# Related Files
internal/datetime/format.go, internal/expression/luxon.go, internal/interop/n8n/moment_tokens.go, internal/interop/n8n/ai_exports.go, internal/interop/n8n/sql_columns.go, internal/interop/n8n/parameters.go, nodes/error_workflow.go

# Attachments

## Progress

Evidence (2026-12-24): `TestFormatIsLuxons` (14 zones, 8 instants, the Luxon of the Code node), `TestAMomentFormatWritesWhatMomentWrote`, `TestDateTimeFormatsKeepN8nsDefault`, `TestDateTimeKeepsN8nsNamesAndDefaults`, `TestDateTimeVersionOneKeepsItsZone`, `TestAVersionOneDatabaseNodeKeepsItsAdditionalFields`, `TestAnExtractorsOptionalAttributesAreReported`, `TestStopAndErrorCrossesBothWays`, `TestAnExportIsTheNodeN8nHasForIt`, and `TestNoExportLosesAFieldInSilence` over every node type of the catalogue. `make corpus-check` passes on the 38 pinned fixtures with its baseline as it was. The template corpus could not be fetched here (api.n8n.io was not reachable). A real binary: version 1 insert, update and query imported, activated and run against PostgreSQL 16 over a webhook, and the exports read back over the API.
