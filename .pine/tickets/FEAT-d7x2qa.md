---
id: FEAT-d7x2qa
title: The dashboard stays put and says what happened
status: done
priority: high
labels:
    - dashboard
    - ux
    - i18n
created: "2026-12-23T02:00:00Z"
updated: "2026-12-23T02:00:00Z"
---

# Description

A sweep of every signed-in page outside the editor, with 300 workflows, 2,000 executions, long values, a phone, a slow server and one that goes away. The one-time key dialog hid its own Copy button, one long variable made Settings wider than the window, the executions list blanked on every filter and lost its place on Back, a run's graph opened under the fold, and an Indonesian dashboard wrote English dates.

# Acceptance Criteria
- [x] A dialog is never wider than itself, and Settings and API fit the window at 1440, 1280 and 390
- [x] The executions list keeps its rows while it reads, says when it is not being updated, and recovers by itself
- [x] Back from a run, and "All executions", land on the same rows at the same place
- [x] A run is titled by its workflow and its canvas fits the window
- [x] Dates and list summaries follow the app's language; list times leave out seconds
- [x] Switching a workflow, renaming, saving a schedule or variable, revoking and retrying each say so, and focus stays

# Implementation Plan

# Notes

`when()` (`web/src/lib/dashboard/when.ts`) is the one list time; `dateLocale()` is the one locale for dates. `formatTimestamp` without a locale now follows the app's language, embeds still pass their own.
