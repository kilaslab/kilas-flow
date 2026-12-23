---
id: FEAT-c7h3qn
title: The first hour on the canvas has nothing in the way
status: done
priority: high
labels:
    - editor
    - accessibility
    - ux
created: "2026-12-23T07:00:00Z"
updated: "2026-12-23T07:20:00Z"
---

# Description

People new to the editor got stuck in the same places. The toolbar of a chat model just added lay over the "+" of Memory and of Tools. One missing field was said up to four times, half of it in the server's words. Trying a form asked for a request as JSON. The keyboard could not get from a "+" into the picker, nor from a new step into its panel. "View execution" asked to save or lose the changes.

# Acceptance Criteria
- [x] A model, a memory and a tool are added to an agent by plain clicks one after the other, at 1440 and at 1280 px
- [x] A refused run, activation or save lists each fault once, over the canvas, in the reader's words, and the line opens the node
- [x] Execute on a Form trigger asks the form's own questions, with an example answer in each; the submission can be edited as JSON; an active form can be opened from there
- [x] A small workflow is built, saved and run with the keyboard alone
- [x] A run opens in its own tab, and a step run from its toolbar keeps the focus
- [x] On a phone the workflow's name and its switch stay in sight
- [x] A toast stops above the run buttons
- [x] A step added beside a wide node stands clear of it
- [x] The editor's outline shows while its code still loads

# Notes

The item a tried form starts from is the one `internal/webhook/form.go` makes of a submission, with `formMode` set to `test`. The rule is in `web/src/lib/workflow-editor/form-sample.ts`.
