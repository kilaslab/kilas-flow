---
id: FEAT-n7q4wd
title: A step that has not run yet shows what comes in
status: done
priority: high
created: "2027-01-01T08:20:00Z"
updated: "2027-01-01T08:20:00Z"
---

# Description

A step added after one that already ran opened with "No input data yet". Its
fields could only be seen, and dragged into a parameter, after running the
whole workflow again.

The node view now shows what the steps before it put out, on the outputs it is
connected to (`expectedInput` in expected-input.ts), or their pinned data, and
says that the step itself has not run. Expression suggestions read the same
items, so the "false" side of an IF no longer suggests the "true" side's fields.

The side panel of a trigger no longer shows an empty Input under "Last run".

# Acceptance Criteria
- [x] A new step after one that ran lists that step's fields, which can be dragged
- [x] The output the wire leaves decides, also for IF, Switch and Merge
- [x] A step whose own run is known shows that run, as before

# Related Files

- web/src/lib/workflow-editor/expected-input.ts
- web/src/lib/components/workflow-editor/node-view.svelte
- web/src/lib/components/workflow-editor/workflow-editor.svelte
- web/src/lib/components/workflow-editor/node-run-data.svelte
