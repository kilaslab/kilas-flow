---
id: BUG-c8s4vq
title: Checks that say too little, or the wrong thing
status: done
priority: medium
labels:
    - api
    - cli
    - packs
    - docs
created: "2026-12-24T02:00:00Z"
updated: "2026-12-24T06:00:00Z"
---

# Description

Several checks passed what could not work, refused what was right, or told their reader nothing he could act on. `workflow validate` called a workflow valid whose expressions read a name that never has a value. A run took text or a list as its input. The short row filter refused `isEmpty` without a value. The CLI kept the server's reasons to itself. The MCP tools spoke of flags. `pack validate` passed a pack that named things that do not exist. The server warned about variables the CLI reads. The Codex skills went into a folder Codex calls deprecated. A package comment and a generated report were wrong.

# Acceptance Criteria
- [x] Validate refuses an expression that always reads an unknown name, and warns where it may not be read: `TestValidateReportsNamesThatNeverHaveAValue`
- [x] No expression in the examples, packs, skills, tests or docs is reported by mistake: `TestNoShippedExpressionReadsANameWithoutAValue`
- [x] A run answers 422 for an input that is not an object; none, `null` and `{}` still run: `TestARunRefusesAnInputThatIsNoObject`
- [x] `isEmpty` and `isNotEmpty` filter rows with an empty value, or with none when no other condition needs one, for the list and the count: `TestTheShortRowFilterTakesConditionsWithoutAValue`
- [x] No value of the short filter moves onto another condition: a raw `;` is kept, a broken escape is refused, and so is a list that is short: the same test
- [x] The `metadata` and `customData` filters keep a condition with a `;`: `TestTheTenantKeySetsHostMetadataAndTheListFiltersByIt`, `TestExecutionsAreFilteredByCustomData`
- [x] A refused request prints the server's reasons on a terminal; `--json` is as before: `TestARefusedWorkflowSaysWhyOnATerminal`
- [x] At most 20 of them, each with its place, and nothing in them or in the headline acts on the terminal: `TestAFailureListsTheServersReasons`, `TestAHeadlineCannotActOnTheTerminal`
- [x] No MCP tool's description, failure or next step names a flag or a standard stream: `TestMCPListingHasNoCommandLineWording`, `TestMCPFailuresHaveNoCommandLineWording`, `TestMCPTypeRefusalsNameTheProperty`
- [x] What the caller typed comes back as it was typed: `TestMCPWordingLeavesTheCallersTextAlone`, `TestARewordedSentenceKeepsItsValues`
- [x] `[1, 2].map(String)` and `.filter(Boolean)` run as in the Code node: `TestAListMethodTakesAFunctionByName`
- [x] `pack validate` finds a name in a pack that points at nothing, and installing such a pack is refused: `TestANameThatPointsAtNothingIsRefused`, `TestInstallRefusesAPackThatLoadsAndCannotWork`
- [x] A server that already has such a pack still starts, and logs what cannot work: `TestBootNamesWhatInAPackCannotWork`
- [x] No boot warning about a variable the CLI or `make dev` reads: `TestTheVariablesTheCLIAndTheMakefileReadAreNotReportedAsUnknown`
- [x] `skills install --target codex` writes to `.agents/skills`; an older copy is found and named, and never deleted: `internal/cli/verbs_skills_codex_test.go`
- [x] The generator's report gives a command that works: `TestTheReportSaysTheWholeCommand`

# Implementation Plan

# Notes

Saving, activating and running a workflow do not use the new expression check, so nothing that runs today stops.

A row filter that mixes `isEmpty` with a condition that compares needs a value for each, empty for `isEmpty`. Guessing which value was left out could list the rows of another filter.

A credential type that `pack validate` does not know is a warning, because another pack may bring it.

# Related Files
internal/api/handlers/query_values.go, internal/expression/inspect.go, internal/nodepack/references.go, internal/cli/mcp_wording.go

# Attachments

## Progress
