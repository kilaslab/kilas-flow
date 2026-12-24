---
id: BUG-t7f3kd
title: Trigger filters, file types, numbers from text and files in expressions
status: done
priority: medium
labels:
    - engine
    - expressions
    - files
    - embed
created: "2026-12-24T02:00:00Z"
updated: "2026-12-24T09:00:00Z"
---

# Description

Seven small bugs. A trigger's "Only run when" read `$today` in UTC, so a workflow in Jakarta dropped the calls of its first seven hours. A Telegram voice note was no audio to Transcribe, because a download kept the type `application/octet-stream`. `parseFloat('12px')` was NaN. Expressions could not read what a file is called. `editor.run()` in a session with `hideRun` answered ok and started nothing. A node with Retry on Fail that continues on failure had its tries stored as runs. The Gmail Trigger that starts on sent mail was fixed before this branch, in #526.

# Acceptance Criteria
- [x] A trigger filter's clock is the workflow's zone, else the server's, for webhooks and node packs: `TestTriggerFilterReadsTheClockInTheWorkflowsZone`
- [x] The same for a host event, where each workflow has its own day: `TestPublishReadsAFiltersClockInTheWorkflowsZone`
- [x] A zone that cannot be read answers 503 with a time to retry, and does not drop the event: same tests
- [x] A download without a type gets one from its name, then its bytes, on a machine without a mime table too: `TestMediaTypeOfADownload`, `TestHTTPRequestTellsAnUntypedFilesType`, `TestGetFileTellsAVoiceNoteByItsName`
- [x] HTML, SVG, XML and scripts are never guessed: same tests
- [x] An agent is sent a PNG, JPEG, GIF or WebP by its bytes, and no HEIC or TIFF whose type was guessed: `TestADownloadedPictureReachesTheModelAsWhatItIs`
- [x] Every step that makes a file tells its type, on a machine with a mime table too: `TestEveryStepTellsAnUntypedFilesType`, `TestAChatFileIsCheckedByItsTypeAndItsContents`
- [x] A Telegram voice note goes into Transcribe with nothing in between: `TestATelegramVoiceNoteCanBeTranscribed`
- [x] `parseFloat`, `parseInt` and `Number` answer what the Code node's engine answers: `TestNumbersAreReadFromTextAsInJavaScript`
- [x] `$binary` and `.binary` read a file's name, extension, type and size, and no ID: `TestExpressionsReadAnItemsFiles`, `TestAWholeItemIsWrittenWithoutItsFiles`
- [x] An item's own field named `binary` is read as before, on an item with a file too: `TestAFieldNamedBinaryComesBeforeTheFiles`
- [x] The preview under a field answers what the run saw: `TestEvaluateExpressionAtANodeAnswersWhatItsParametersSaw`
- [x] `editor.run()` is refused with the editor's own reason where it starts nothing: `runSkip` in `run-trigger.test.ts`, `refuseRun` in `commands.test.ts`
- [x] A publish answers 503 with Retry-After while the database is away: `TestAPublishTheDatabaseDidNotAnswerForSaysWhenToRetry`
- [x] Every try of a node that continues on failure is an attempt of one run, across a wait and in a loop: `TestEveryTryOfAPerItemRunIsAnAttemptOfThatRun`
- [x] The same where the answer completes the item, runs the node again or is refused, and on the row a run ends on: `TestTriesAreCountedAcrossAWait`, `TestARefusedResumeIsTheTryThatWaited`, `TestTheRowARunEndsOnNamesItsRun`, `TestATransactionThatFailsTheRunNamesItsRun`, `TestCancelWaitingRecordsTheNextTryOfItsRun`
- [x] The badge and the Logs column count runs, live and settled: `run-overview.test.ts`, `event-stream.test.ts`, `TestANodesEventsNameTheRunsOfTheRecord`
- [x] A Gmail Trigger starts on neither drafts nor sent mail unless asked: `TestGmailTriggerDoesNotStartOnTheMailTheWorkflowSends`, already there

# Implementation Plan

# Notes

The zone is read from the workflow's version when a filter has an expression, and remembered. It is not stored beside the filter, so a workflow that is active already needs no new activation.

A whole item written out of an expression, `{{ $input.item }}`, stays without its files, so a saved workflow sends what it did.

A guess never names a picture other than PNG, JPEG, GIF or WebP, so every other `image/` type was declared by somebody, and an agent sends it as before. The mark on a file that its type was guessed was the other way, and more to keep.

`Number([])` is 0 and `[] * 1` stays NaN. Following JavaScript in arithmetic would change expressions that work, such as `$json.qty * 1 || 1` on a list, and comparisons such as `$json.list > 0`.

In the Code node, `$('Node').item` still has no files. The editor's suggestions list `$binary`, not the names under it.

# Related Files
internal/triggerfilter/triggerfilter.go, internal/engine/workflow_timezone.go, internal/binary/mediatype.go, internal/expression/numbers.go, internal/workflow/filemetadata.go, internal/engine/runner.go, internal/events/events.go, internal/api/handlers/events.go, web/src/lib/embed/commands.ts, web/src/lib/workflow-editor/run-overview.ts

# Attachments

## Progress
