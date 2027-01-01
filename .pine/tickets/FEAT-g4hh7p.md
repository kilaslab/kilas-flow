---
id: FEAT-g4hh7p
title: Google Drive search, download, and move
status: done
priority: high
labels:
    - google
    - drive
deps:
    - FEAT-mc6s65
parent: EPIC-hkypt5
created: "2026-09-21T12:03:36Z"
updated: "2026-09-21T13:39:52Z"
---

# Description

Template 3647 needs Drive Search, Download, and Move. The same node also covers the rest of the RAG subset (copy/upload/share/folder CRUD). Drive Trigger polls a folder with a leased cursor; first tick records `modifiedTime` and emits nothing so history is not dumped into ingest.

# Acceptance Criteria
- [x] `kilasflow.googleDrive` search / download (binary) / move against a stub Drive API
- [x] File and folder CRUD operations on the same node
- [x] `kilasflow.googleDriveTrigger` first tick does not emit historical files
- [x] Calls go through `safehttp` + OAuth Bearer
- [x] Shared Drive is out of scope (parity ticket)

# Implementation Plan
HTTP to Drive API with injectable `driveAPIRoot` for tests.

# Notes
3647 uses Schedule+Search, not Drive Trigger. Trigger is implemented but not a 3647 blocker.

# Related Files
- `nodes/google_drive.go`
- `nodes/google.go`
- `nodes/google_test.go`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-21.

- Base: `c2e302d7` (last commit at or before ticket created 2026-09-21)
