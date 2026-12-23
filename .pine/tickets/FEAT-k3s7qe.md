---
id: FEAT-k3s7qe
title: An answer can send one header several times
status: done
priority: medium
labels:
    - api
    - webhook
    - editor
created: "2026-12-23T16:10:00Z"
updated: "2026-12-23T16:45:00Z"
---

# Description

A login that hands out a session and a refresh cookie needs two `Set-Cookie` headers in one answer. Headers travelled as one value per name from the Respond to Webhook node to the caller, so only one cookie arrived. The n8n importer kept the last of two rows for the same reason, and the editor's field could not hold a name twice.

# Acceptance Criteria
- [x] A name on two rows is sent twice, from a queued, an inline and a fast run, with a file, in an immediate answer and a stream
- [x] Headers that hold one value are sent once, with the last one
- [x] The security headers the server sets cannot be weakened by naming them twice
- [x] Answers stored before are read as they were, and one stored now still holds one value where an older server looks
- [x] The editor shows two rows and stores a list; other key/value fields are unchanged
- [x] An n8n import and export carry every row and say that n8n sends the last one
- [x] The log in guide shows a session with a refresh cookie, tried against a running server

# Implementation Plan

# Notes

`headers` keeps one value of each name and `repeatedHeaders` beside it holds the lists, because an older server skips a list under `headers` and would send no cookie at all during a rolling update.

Which headers are sent once is decided in one place, `internal/webhook/response_headers.go`.

A trigger's own headers, stored as a map by the editor, were exported in a shape n8n does not read. They are now written as its list.
