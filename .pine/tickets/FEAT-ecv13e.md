---
id: FEAT-ecv13e
title: Gmail Trigger and Get for inbox RAG
status: done
priority: high
labels:
    - google
    - gmail
deps:
    - FEAT-mc6s65
    - FEAT-wcmk3r
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:52Z"
---

# Description

Template 5908 is Gmail Trigger → Gmail Get → insert, plus Chat/Agent retrieve-as-tool. Send is implemented but not blocking ingest.

# Acceptance Criteria
- [x] `kilasflow.gmailTrigger` polls `users.messages` with a leased cursor
- [x] First tick records listed ids and emits nothing
- [x] Later ticks skip already-seen message ids
- [x] `kilasflow.gmail` Get / Get Many / Send
- [x] Credential type `gmailOAuth2`

# Implementation Plan
Poller uses the shared Google client. Drafts, labels, reply, threads, attachments are the low-parity ticket.

# Notes
Hosted/public Chat Trigger remains out of scope; 5908 uses the editor chat trigger already on this branch.

# Related Files
- `nodes/gmail.go`
- `nodes/google_test.go`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
