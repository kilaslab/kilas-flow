---
id: FEAT-f1h8pg
title: 'The first hour: forms sent twice, the first load, and words'
status: done
priority: medium
labels:
    - forms
    - web
    - performance
created: "2026-12-23T07:20:00Z"
updated: "2026-12-23T07:20:00Z"
---

# Description

What a person meets first had rough edges. A hosted form pressed twice, or reloaded after sending, started two runs. The first page needed 85 files, found one level at a time, which on a slow phone connection is six seconds of nothing. A column called "Nama lengkap" was refused without an offer, and an Indonesian browser opened an English app.

# Acceptance Criteria
- [x] The same answers from the same copy of a hosted form start one run, across server processes, on SQLite and PostgreSQL, with no migration; the repeat reads the same thank-you page or goes on to the same next page
- [x] Opening the form again, correcting an answer, and posts from a program each start a run as before
- [x] The send button says "Sending…" without a script
- [x] The workflow list asks for 32 files instead of 85, all named in the document it opens with; the editor's files load while the workflow is being named
- [x] A refused column name comes with one that works; the credential type can be searched; the first visit takes the browser's language and Settings has the choice

# Notes

A submission is remembered as a delivery claim (webhook_deliveries), the row a webhook sender's delivery ID already uses, for 24 hours. The editor itself still loads CodeMirror (about 190 KB compressed) before the first canvas; it is only needed once a code or expression field opens.
