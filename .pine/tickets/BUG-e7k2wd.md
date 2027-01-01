---
id: BUG-e7k2wd
title: The editor writes, hides or keeps quiet about what a field holds
status: done
priority: medium
labels:
    - editor
created: "2027-01-01T08:00:00Z"
updated: "2027-01-01T08:00:00Z"
---

# Description

Four things from the bug hunts:

- A field dragged into a box that takes the names of fields (Sort, Remove Duplicates, Summarize, ...) went in as `{{ $json.id }}`, which names nothing.
- In a low window the "Last run" part of the panel cut off the list of suggestions under an expression.
- `{{ $json.tier }}` saved without the expression mark is compared or sent as text, and nothing told.
- A tool of the editor's chat could spin for good after a dropped connection, and a stream opened on a waiting run after a restart said nothing.

# Decision

A parameter says that it holds names with `typeOptions.fieldNames`, `one` or `list`. A name that no list can hold (an entry of a list, an inner field with a comma or a dot) becomes the field around it.

Text without the mark stays text: a saved workflow may mean it. It is a warning of `POST /workflows/validate`, which `workflow create` and `update` pass on, and a notice in the editor with a button. Only a text that reads a name of the expression language counts.

# Acceptance Criteria
- [x] `TestBoxesOfFieldNamesSaySo`, `field-names.test.ts`, `node-view.spec.ts`
- [x] `list-place.test.ts`, `panel-fields.spec.ts`
- [x] `TestValidateWarnsOfExpressionsWrittenAsText`, `TestWorkflowCreateSaysWhatTheServerWarnsOf`, `written-as-text.test.ts`, `condition-operators.spec.ts`
- [x] `settledTools` in `chat-stream.test.ts`, `TestStreamSaysThatARunWaitsWhenItsHistoryIsGone`

# Related Files
internal/property/property.go
internal/interop/n8n/text_expressions.go
internal/api/handlers/workflow_validate_expressions.go
internal/api/handlers/executions.go
web/src/lib/components/workflow-editor/property-field.svelte
web/src/lib/components/workflow-editor/expression-text.svelte
