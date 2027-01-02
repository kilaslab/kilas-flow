---
id: BUG-b8bwhw
title: Importer does not map *Tool variants of native nodes (httpRequestTool, gmailTool, postgresTool)
status: done
priority: medium
labels:
    - n8n
    - importer
    - ai
deps:
    - FEAT-cf5n4j
parent: EPIC-8rbys7
created: "2026-09-23T01:17:54Z"
updated: "2026-10-09T13:33:35Z"
---

# Description

This blocks n8n's own onboarding template 6270 (its "Get Weather" tool is an httpRequestTool). BUG-6jvcs5 closed with this item unchecked.

Found by the 2026-09-23 n8n-parity and UX audit (source reports: node-gap; finding ids: NG-14). The evidence paths refer to that session's scratchpad, and the summary is in `.pine/attachments/EPIC-8rbys7/`.

**n8n:** Every usableAsTool node exports as `<type>Tool`. Google Calendar Tool appears in 17 templates, Google Sheets Tool in 16, Gmail Tool in 16, HTTP Request Tool in 9, Postgres Tool in 7 and Telegram Tool in 3. All tool variants together appear in 5.9% of templates, and those whose base node is already native in 3.4%.

# Steps to Reproduce

Import Manual → AI Agent ← OpenAI model + tool X, using real instances: httpRequestTool 6035 (`url`, `sendQuery`, `toolDescription`), gmailTool 4366, googleSheetsTool 19348.

# Expected

`<mapped base>Tool` maps onto the KilasFlow tool variant, using the base node's parameter translator plus `toolDescription`.

# Actual

- All are blocking placeholders ("KilasFlow has no equivalent of the n8n node \"n8n-nodes-base.httpRequestTool\"…"), even though `kilasflow.httpTool`, `kilasflow.gmail` and `kilasflow.postgres` exist.
- This blocks n8n's own onboarding template 6270 ("Get Weather" httpRequestTool).

# Acceptance Criteria
- [x] A generic rule maps `<type>Tool` onto the KilasFlow tool variant whenever the base node is mapped, carrying `toolDescription`
- [x] httpRequestTool, gmailTool, postgresTool and telegramTool import and run as agent tools (import: `TestAToolVariantOfAMappedNodeImportsAsItsKilasFlowTool`, `TestAGmailToolImportsAsTheGmailToolForm`, `TestAPostgresToolImportsWithItsValuesBound`, `TestATelegramToolImportsAsThePacksToolForm`, each compiling on an agent; run: `TestImported6270WeatherToolRuns` and `TestAnImportedTelegramToolRuns` run the imported tool through an agent, and FEAT-cf5n4j's `nodes/tool_form_run_test.go` runs the Gmail, Telegram and PostgreSQL forms, with `TestPostgresToolLive` against a real server)
- [x] Template 6270 imports with no blocking issue (its Get Weather httpRequestTool now imports and compiles on an agent; asserted on a fixture shaped like that tool, not on the template itself, which is not in the repo, so the template's other nodes are unverified) (`TestTemplate6270ShapeImportsAndCompiles`: chat trigger, agent 2.2, Gemini model with options only, window memory, sticky notes and Get Weather 4.2 import with no blocking issue apart from re-binding the Gemini credential, and compile; `TestImported6270WeatherToolRuns`. The real template's RSS Feed Read tool is still a placeholder: there is no RSS node, FEAT-kfmq1z)

# Implementation Plan

Add a generic rule to `byN8NType`: when a type ends in `Tool` and its base is mapped and has a KilasFlow tool variant, translate with the base translator and carry `toolDescription`.

# Notes

Related tickets: BUG-6jvcs5

Related (from the audit): BUG-6jvcs5 (done). Its unchecked item "n8n's current tool variants (httpRequestTool, postgresTool...) are not mapped" still reproduces.

# Related Files

`results-ai.json` (HTTP Request Tool base, Gmail Tool, Google Sheets Tool). `internal/interop/n8n/n8n.go` has no `…Tool` entries apart from dataTableTool.

# Progress

- 2026-10-08: `byN8NType` falls back to `toolVariantMapping`: an n8n `<base>Tool` whose base node is mapped, and whose base KilasFlow type has an entry in `toolVariants`, imports with that tool's translator (the base node's translator plus `toolName`/`toolDescription`). The mapping is import-only, so the KilasFlow tool still exports through its own entry. `toolVariants` holds one entry today: `kilasflow.httpRequest` -> `kilasflow.httpTool` (`httpToolToKilas`, which is `httpToKilas` plus the tool fields). httpRequestTool therefore imports, carries `toolDescription`, and compiles on an agent.
- A `<base>Tool` whose base node imports but has no KilasFlow tool form stays a blocking placeholder, but the diagnostic now says so ("KilasFlow imports the n8n node \"n8n-nodes-base.gmail\", but not its agent-tool form ...: there is no kilasflow.gmail tool here yet") instead of "no equivalent".
- Tests: `internal/interop/n8n/tool_variant_import_test.go` (a 6270-style agent with an httpRequestTool imports with no blocking issue and compiles; gmailTool placeholder names the missing tool form).

## Remaining

- gmailTool, postgresTool and telegramTool still import as placeholders: KilasFlow has no Gmail, Postgres or Telegram tool node. Each needs a tool node in `nodes/` (derived with `toolVariantOf`) plus an agent tool kind that runs the base executor with `$fromAI` arguments, the way `httpToolFrom` runs the HTTP executor. Once a tool node exists, its import is one line in `toolVariants`.

## Progress (2026-10-09)

- FEAT-cf5n4j shipped the three tool forms (`kilasflow.gmailTool`, `kilasflow.postgresTool`, `pack.telegramTool`) and their import: `toolVariants` now maps `gmailTool`, `postgresTool` and `telegramTool`, through a generic translator derived from the base mapping (`toolFormToKilas`), and exports them back as n8n's `<base>Tool` (`toolVariantExportMapping`). The "Remaining" item above is done.
- The httpRequestTool translator now shares `withToolFields` with the tool forms; its behaviour is unchanged.
- Template 6270: a fixture with the template's shape as the 2026-09-23 import report records it (13 nodes, of which the RSS Feed Read tool is left out) imports with no blocking issue apart from the Gemini credential and compiles, and its Get Weather tool runs through an agent against a stand-in weather service. The template itself still carries `n8n-nodes-base.rssFeedReadTool`, a placeholder until the RSS Read node exists; that is noted on FEAT-kfmq1z rather than filed again.
- A `<base>Tool` whose base node imports but has no tool form here (googleDriveTool, for one) is still a placeholder that says so (`TestAToolVariantWithNoKilasFlowToolSaysSo`, moved off gmailTool).

# Attachments

## Work Evidence

Closed by `pine close --evidence` on 2026-10-09.

- Base: `018af94f` (last commit at or before ticket created 2026-09-23)
- Commits (7):
  - `d2d30efe` — merge: Gmail, PostgreSQL and Telegram run as agent tools through one generic tool-form table, model values reach executors only as data, and the Google nodes and Stop and Error never evaluate a resolved value again (FEAT-cf5n4j, BUG-b8bwhw, BUG-prhxdy, BUG-vqghpm)
  - `28cfed8a` — chore(pine): FEAT-cf5n4j and BUG-b8bwhw record the tool forms' evidence, and memory notes n8n's tool-form facts
  - `ce0645fb` — chore(pine): the 2026-10-09 parallel wave moves its tickets to doing
  - `a261f8b2` — chore(pine): BUG-b8bwhw's remaining tool variants wait on their tool nodes, ticketed as a feature
  - `cd11bf41` — merge: httpRequestTool imports as the HTTP tool; a self-calling Workflow Tool imports valid; legacy agents import as Tools Agents (BUG-b8bwhw partial, BUG-ppvyzr, BUG-phv0r9)
  - `fd9a01a7` — BUG-b8bwhw (partial): an n8n <type>Tool imports as the KilasFlow tool of its mapped base node, so httpRequestTool (template 6270's Get Weather) runs on an agent
  - `2f8e9b16` — chore(pine): the n8n-parity and UX audit, and the plans it produced
