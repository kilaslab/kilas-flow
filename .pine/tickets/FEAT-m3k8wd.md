---
id: FEAT-m3k8wd
title: What an embedded user sees reads as one language and one product
status: done
priority: medium
labels:
    - embed
    - i18n
    - editor
created: "2026-12-23T01:10:00Z"
updated: "2026-12-23T01:10:00Z"
---

# Description

An editor embedded with `locale: 'id'` still showed node names, settings and branches in English, a failed step opened with the method, path and status code, the toolbar repeated the canvas's Execute, and the data table named its columns and types the way the schema does.

# Acceptance Criteria
- [x] Built-in nodes, their settings and the settings every node has are in the reader's language, stored values are not touched, and a search by the English name still finds them
- [x] A Go test fails when a covered node gains a text without a translation, or a translation has no node left
- [x] A recorded error shows the service's sentence first and folds the request under it
- [x] An embedded editor has one Execute, and a session minted for test runs shows a label instead of a dead switch
- [x] A data table whose columns the reader cannot change shows titles, readable dates and short identifiers
- [x] The Indonesian catalogue says "otomasi" for a workflow

# Implementation Plan

# Notes

The node words live in the web layer (`web/src/lib/i18n/node-copy/`), keyed by their English text, so the API and stored documents stay as they were. A type that is not listed, and every pack, keeps its own words.
