---
id: BUG-r6k2mw
title: Files that steps mix up or rename, and dates compared unlike their text
status: done
priority: high
labels:
    - nodes
    - files
    - dates
created: "2026-12-27T04:00:00Z"
updated: "2026-12-27T07:10:00Z"
---

# Description

Found by comparing generated workflows on two builds, and by sending files of many sizes and names through every step that takes one.

# Acceptance Criteria
- [x] A text condition reads a date as its text: `TestADateBesideATextIsItsText`
- [x] Date & Time counts `{{ $now }}` in its own offset when no zone is chosen: `nodes/datetime_test.go`
- [x] Stop and Error, Respond to Chat, Convert to File and Pinecone write a date as its text
- [x] Extract From File and HTML read no other file for a field that is not there: `nodes/extract_test.go`
- [x] A ZIP archive holds every file under a name of its own: `nodes/compression_test.go`
- [x] Send Email and HTTP Request keep the name of a file: `nodes/email_test.go`, `nodes/http_test.go`
- [x] A saved data table step counts rows, not objects in a JSON column: `TestProjectTraceCountsNoCellAsARow`

# Related Files
internal/conditions/conditions.go, internal/datastore/trace.go, nodes/datetime.go, nodes/extract.go, nodes/compression.go, nodes/email.go, nodes/http.go
