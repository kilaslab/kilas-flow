---
id: BUG-m4x8sg
title: Messages that say what to do, and values that came to nothing without a word
status: done
priority: medium
labels:
    - engine
    - nodes
created: "2027-01-01T08:30:00Z"
updated: "2027-01-01T08:30:00Z"
---

# Description

A run that reached its limit said "context deadline exceeded". The link of a cancelled run said that somebody had answered. Detect per file told people to convert a JSON or PDF file that the next operation in the list reads. A ZIP archive with a password was a broken one.

A text made of parts stayed when its part came to nothing: `wa-{{ $json.phone }}` was one conversation for everyone without a phone, `cart:{{ … }}` one Redis key for every item, and `{{ $json.name }}.pdf` one file that each item wrote over. An Amount that came to nothing left a date as it was.

# Decision

A key is refused when all of its expressions came to nothing. One that still has a part, such as `{{ $json.shop }}:{{ $json.customer }}` with a customer alone, goes through. A file is refused when nothing but an extension or a folder is left.

Steps saved before 0.2.0 go on as they were (`resultsBefore020`), because such a step may have worked for its author. The setting now stands for more than empty items, so the export to n8n asks `workflow.GoesOnWithNothing` before it writes `alwaysOutputData`.

# Acceptance Criteria
- [x] `TestARunThatTakesTooLongNamesItsLimit`, also in a sub-workflow and at the server's highest limit
- [x] `TestAFormOfARunThatWasStoppedSaysSo`, `TestAnApprovalOfARunThatWasStoppedSaysSo`
- [x] `TestAKeyWithoutItsValueIsRefused`, `TestASessionKeyWithoutItsValueIsRefused`, `TestAFileWithoutItsNameIsRefused`
- [x] `TestAnAmountThatCameToNothingIsRefused`, `TestAnAmountThatLeadsToNoDateIsRefused`, `TestADateIsNotMovedByNothing`

# Related Files
internal/engine/run_limit.go
nodes/missing_parts.go
internal/datetime/shift.go
