---
id: FEAT-5xp08w
title: 'Per-workflow execution saving: honour the n8n save-execution settings in the engine, importer and settings dialog'
status: done
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T16:39:40Z"
updated: "2026-12-15T05:40:00Z"
---

# Description

Split out of FEAT-fpqg78 on 2026-12-02. The Workflow settings dialog writes `executionTimeout`, `errorWorkflow` and `timezone`, which the engine honours. n8n's four save-execution settings (`saveDataSuccessExecution`, `saveDataErrorExecution`, `saveManualExecutions`, `saveExecutionProgress`) are read by no Go code, and the importer drops them. A dialog field for them would do nothing.

Honouring them means the engine not keeping (or deleting) a finished run. Everything that reads a run after it ends has to be traced first: `run --wait`, the editor's run view, webhook responses, sub-workflow callers, the error workflow, retries and retention.

# Acceptance Criteria
- [x] The engine honours the four settings per workflow, with the instance default unchanged when they are absent. `keepsRun` (internal/engine/execution_saving.go) applies n8n's rules; `TestKeepsRunFollowsN8NsRules`, `TestAManualRunFollowsSaveManualExecutionsAlone` (absent settings keep the run), `TestSaveExecutionProgressFalseWritesTheTraceAtTheEnd`, `TestCompileRefusesAMalformedSaveSetting`.
- [x] Every reader of a finished run still works when the run is not saved (each one named and tested). See the reader list in Progress below.
- [x] The importer carries the settings and the exporter writes them back. `TestExecutionSavingSettingsSurviveAnImportAndAnExport`, `TestAMalformedExecutionSavingSettingIsNamedNotCarried`.
- [x] The Workflow settings dialog offers them, written to `document.settings`. Four selects in workflow-settings-dialog.svelte; `readSettingsForm`/`applySettingsForm` covered by the "execution saving settings" block of workflow-settings.test.ts.

# Notes

## Progress (2026-12-15)

Design: deferred discard of the whole row. A run that is not kept executes and
is stored as usual; when it ends, `Service.applySaving` stamps
`executions.discard_after = finished_at + 5 minutes` (`DefaultUnsavedGrace`,
`ServiceDeps.UnsavedGrace`), and `startUnsavedExecutionSweeper` (every minute,
every process role) calls `GORMExecutionStore.DiscardUnsaved`, which removes
the row through `deleteExecutionRows`, the retention and delete path, after
the binary discard callback. Whole row rather than a stub: usage
(`usage_days`) and the outbox are written in the terminal transaction, so
nothing needs the row afterwards, and a stub in history would contradict "not
saved". A waiting run is never marked (`keepsRun` keeps every non-terminal
status, and `MarkUnsaved` only matches finished statuses). Migration 000043
adds `discard_after` with an index. `saveExecutionProgress: false` stops the
live per-node insert but keeps the live event; rows reach storage in the
terminal flush or the suspend checkpoint. With the PostgreSQL relay on it is
read as true, because other processes read the rows. No API change: settings
are an open map and `discard_after` is not exposed.

Terminal paths that apply the settings: `runOnce` (success, failure after the
error workflow, recovered cancelling), `failPersist`, `persistChild`,
`Cancel` of a queued or waiting run, `SweepWaits`, and the crash settlement
inside `ClaimNext` (`OnCrashSettled`).

Readers and coverage:
- `run --wait` / CLI: polls `GET /executions/{id}`.
  `TestAnUnsavedRunIsServedByTheAPIUntilTheSweepDeletesIt` (whole record and
  trace while inside the grace period, 404 after the sweep).
- Editor run view and live events: the same API test covers the record and
  `GET /executions/{id}/events` (terminal frame, 404 after the sweep);
  `TestSaveExecutionProgressFalseWritesTheTraceAtTheEnd` covers the live feed
  (each node published once, rows durable at the end; durable mid-run with
  the relay); `TestAnUnsavedManualRunIsWholeUntilTheSweepDiscardsIt` covers
  the trace and output read right after the run.
- Webhook responses: `TestAWebhookWhoseRunsAreNotKeptStillAnswersItsCaller`
  (lastNode through the broker; responseNode read from storage by a boundary
  with no broker), then swept.
- Sub-workflow callers: `TestAnUnsavedSubWorkflowStillReturnsItsItemsToTheCaller`.
- Error workflow trigger: `TestAnUnsavedFailureStillStartsItsErrorWorkflow`.
- Retries: `TestAnUnsavedRunCanBeRetriedAndTheRetryFollowsTheSuccessSetting`.
- Retention and pruning: shared deletion path; `TestAnUnsavedExecutionIsReadableUntilItsTimeAndThenDiscardedWithItsRows`
  (node runs, plans and the binary callback), `TestOnlyAFinishedExecutionIsMarkedUnsaved`,
  `TestRetentionSweepersAreWired` (the new starter).
- Usage metering: counted. The repository test above reads `Usage` after the
  row is gone and still counts the run.
- Test runs: `TestAnUnsavedManualRunIsWholeUntilTheSweepDiscardsIt` runs a
  `test: true` run too; a test run is a manual run and follows
  `saveManualExecutions`.
- Found by tracing: "Execute step" partial runs building on the last manual
  run (`TestExecuteStepBuildsOnAnUnsavedRunUntilItIsDeleted`), waits
  (`TestAWaitingRunIsNeverDiscardedAndItsCheckpointIsAlwaysWritten`), an
  expired wait (`TestAnExpiredWaitIsDiscardedWhenItsSettingsSaySo`), a
  cancelled queued run (`TestACancelledQueuedRunFollowsItsSettings`), a crash
  settlement (`TestACrashSettledRunFollowsItsSettings`). The outbound
  notification is written in the terminal transaction and its deliverer never
  reads the execution. A duplicate webhook delivery after the row is gone
  falls back to 202, as after retention.

Docs: concepts/execution-model.md "Which runs are kept"; n8n-migration.md and
the import-export skill's MAPPING_LIMITS.md list the carried settings.

