---
id: FEAT-k4s7tn
title: The editor answers without moving the canvas, and stops a run
status: done
priority: medium
labels:
    - editor
    - canvas
    - a11y
created: "2026-12-23T02:30:00Z"
updated: "2026-12-23T02:30:00Z"
---

# Description

Every copy, paste and run opened a strip above the canvas that pushed all nodes down and let them jump back. A run could not be stopped from the editor. The shortcut list ignored Escape and lost focus, and a refused activation listed one fault twice and then said "workflow validation failed".

# Acceptance Criteria
- [x] What an action or a run came to is shown over the canvas and can be dismissed; the nodes do not move
- [x] A list or notice that does open above the canvas leaves the nodes where they are on screen
- [x] The canvas's run button is Stop while a run goes, and a stopped run is not reported as a failure
- [x] The shortcut list closes on Escape, needs no scrolling on a laptop and gives focus back
- [x] Focus returns after renaming the workflow, after cancelling Publish or Restore, and after a restore
- [x] A refused activation lists each fault once

# Implementation Plan

# Notes

A host that does not pass `onStop` (the embedded editor) keeps the button that only says a run is going.
