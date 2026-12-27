---
id: BUG-m1xq7s
title: Steps on the same PostgreSQL rows, isExecuted, and workflows written without the editor
status: done
priority: medium
labels:
    - expressions
    - postgres
    - cli
created: "2026-12-27T00:10:00Z"
updated: "2026-12-27T00:10:00Z"
---

# Description

A last look at the places where the fixes of the bug hunt meet, with everything running at once, found:

- A PostgreSQL or MySQL step saves all its items in one transaction now, so runs that write the same rows in another order wait for each other until the database ends one. On a table with few rows that took a second for each run, and some failed.
- Two imports into a data table that update the same rows did the same on PostgreSQL, and one answered 500.
- `$('Name').isExecuted` failed the step when the node had not run, which is what it is asked for.
- A number, a boolean or an object could not be the value of a text parameter in PostgreSQL.
- PostgreSQL and MySQL inserts and updates of a workflow written over the API, with the CLI or by an agent had "no columns to write".
- Renaming a step left its reads of itself with the old name.
- `$fromAI` after a letter such as İ in the same text was not offered to the model.
- The CLI refused a workflow file that begins with a byte order mark.

# Acceptance Criteria
- [x] Runs that met on the same rows take turns: `TestManyRunsOnTheSameRowsAllSaveTheirItems`, `TestRunsTakeTurnsAfterADeadlockForAWhile`
- [x] Imports that update the same rows all land: `TestBatchesOfUpsertsOnTheSameRowsAllLand`
- [x] isExecuted is false for a node that did not run: `TestIsExecutedOfANodeThatDidNotRunIsFalse`
- [x] Text parameters: `TestATextParameterTakesANumberABooleanAndAnObject`
- [x] A mapping without the table's columns: `TestAMappingWithoutTheTablesColumnsWritesWhatItNames`
- [x] Rename: `web/src/lib/workflow-editor/document.test.ts`
- [x] `$fromAI`: `TestExtractFromAIFindsACallAfterLettersOfAnotherSize`
- [x] The byte order mark: `TestWorkflowImportSendsOneFileUnderTheImportEnvelope`

# Notes

- The turns are kept in one process. Runs of two processes can still end each other once, and start over as before.

# Related Files
internal/sqlnode/turns.go, internal/sqlnode/transaction.go, internal/sqlnode/text_parameters.go, internal/datastore/unique.go, internal/expression/evaluator.go, internal/ai/fromai.go, internal/cli/verbs_workflow.go, nodes/postgres_v2.go, web/src/lib/workflow-editor/document.ts
