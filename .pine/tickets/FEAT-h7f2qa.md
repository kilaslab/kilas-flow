---
id: FEAT-h7f2qa
title: The pages people outside the dashboard see are finished pages
status: done
priority: high
labels:
    - forms
    - approvals
    - i18n
    - ui
created: "2026-12-23T02:00:00Z"
updated: "2026-12-23T02:30:00Z"
---

# Description

Hosted forms, their endings and refusals, and the approval page of a sent message were bare: purple on navy, unreadable approval text in dark mode, a card touching both edges of a phone. A checkbox group left empty threw the filled form away, a number box refused decimals, a form answered by its last node showed raw JSON, and the link of a form that was switched off showed a JSON error.

# Acceptance Criteria
- [x] An incomplete submission brings the form back with its answers and the fields marked, and nothing runs
- [x] A number field takes decimals
- [x] A browser that submits a form answered by its last node reads a page, a program still reads the data
- [x] A browser that opens an address nothing answers reads a page, every other caller gets the problem document
- [x] The thank-you page honours the attribution setting
- [x] Approving and declining are told apart at a glance, and the question is readable in dark mode
- [x] The server's own words are Indonesian for a browser that asks for it, and a test fails on a word without a translation

# Implementation Plan

# Notes

The pages still carry no script: the sandbox stays `allow-forms` and nothing else.
