---
id: FEAT-5xp08w
title: 'Per-workflow execution saving: honour the n8n save-execution settings in the engine, importer and settings dialog'
status: todo
priority: medium
parent: EPIC-8rbys7
created: "2026-12-02T16:39:40Z"
updated: "2026-12-02T16:39:40Z"
---

# Description

Split out of FEAT-fpqg78 on 2026-12-02. The Workflow settings dialog writes `executionTimeout`, `errorWorkflow` and `timezone`, which the engine honours. n8n's four save-execution settings (`saveDataSuccessExecution`, `saveDataErrorExecution`, `saveManualExecutions`, `saveExecutionProgress`) are read by no Go code, and the importer drops them. A dialog field for them would do nothing.

Honouring them means the engine not keeping (or deleting) a finished run. Everything that reads a run after it ends has to be traced first: `run --wait`, the editor's run view, webhook responses, sub-workflow callers, the error workflow, retries and retention.

# Acceptance Criteria
- [ ] The engine honours the four settings per workflow, with the instance default unchanged when they are absent
- [ ] Every reader of a finished run still works when the run is not saved (each one named and tested)
- [ ] The importer carries the settings and the exporter writes them back
- [ ] The Workflow settings dialog offers them, written to `document.settings`
