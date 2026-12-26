---
id: BUG-6fxzp7
title: A value PostgreSQL cannot store is answered 422, not 500
status: done
priority: medium
labels:
    - api
    - postgres
created: "2026-12-26T14:40:00Z"
updated: "2026-12-26T15:40:00Z"
---

# Description

A NUL, a lone surrogate or invalid UTF-8 in a path, a query or a text, or a text longer than its column, was answered 500 on PostgreSQL. The caller could not tell what to change. SQLite takes these values.

An account with a blank email and an event with a blank type were answered 500 on both.

# Acceptance Criteria
- [x] The errors 22001, 22021 and 22P05 are answered 422 without the database's text, and any other stays a 500: `TestADatabaseEncodingRefusalIsTheCallersMistake`
- [x] The log keeps the cause as a warning
- [x] A blank email is refused on its field: `TestAnAccountWithABlankEmailIsRefusedOnItsField`
- [x] A blank event type is refused: `TestPublishingAnEventWithoutATypeIsRefused`

# Related Files
internal/api/handlers/problem.go, internal/api/handlers/admin.go, internal/api/handlers/events.go
