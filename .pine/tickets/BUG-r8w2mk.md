---
id: BUG-r8w2mk
title: Merge, long loops, schedules, and mail and feeds in other charsets
status: done
priority: medium
labels:
    - nodes
    - scheduler
    - api
created: "2026-12-26T13:30:00Z"
updated: "2026-12-26T15:00:00Z"
---

# Description

Eight small bugs. Merge's Enrich Input 2 enriched input 1. Loop Over Items failed at the 101st batch unless a maximum was set, though the docs named no such limit. A call to a sub-workflow that is not active answered with a database message. After an outage longer than 512 occurrences, a frequent schedule fired several times in a row. A Schedule node's zone was lost when the schedule was saved through the API or the dashboard, and a cron with a zone of its own could not be activated where the workflow has one. The Schedule form did not say how days, weeks and months are counted. The IMAP trigger garbled mail that is not UTF-8 and could take a text attachment for the body. RSS feeds in ISO-8859-1 or windows-1252 were refused.

# Acceptance Criteria
- [x] Enrich Input 2 keeps every item of input 2 and adds the fields of input 1: `TestMergeCombinesStreamsEveryWayItAdvertises`
- [x] A loop without a maximum works through a long list, up to 10,000 batches: `TestALoopWithoutAMaximumWorksThroughALongList`
- [x] A loop past its maximum says what to change: `TestALoopPastItsMaximumSaysWhatToChange`
- [x] A call to a workflow that is not active says so: `TestASubworkflowThatIsNotActiveSaysSo`
- [x] A long outage fires a frequent schedule once: `TestALongOutageFiresAFrequentScheduleOnce`
- [x] A Schedule node's zone is listed with its cron and kept when it is saved: `TestAScheduleNodesZoneSurvivesTheAPI`
- [x] Mail in other charsets is read, and a text attachment is not the body: `TestTheImapTriggerReadsMailInOtherCharsets`
- [x] A feed in another charset is read: `TestRSSReadReadsAFeedInAnotherCharset`

# Implementation Plan

# Notes

Where both inputs have a field of the same name, Enrich Input 2 now takes input 1's value.

A loop with a maximum of its own keeps it.

"Weeks between triggers" above 1 still runs every week: a stored cron cannot leave weeks out. The form says so now.

The charset tables add about 0.6 MB to the binary.

# Related Files
nodes/executors.go, nodes/loop.go, nodes/subworkflow.go, nodes/webhook.go, nodes/email.go, nodes/rss.go, internal/repository/schedules.go, internal/scheduler/extract.go, internal/scheduler/scheduler.go, internal/api/handlers/schedules.go

# Attachments

## Progress
