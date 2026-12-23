---
id: FEAT-g4r9dt
title: Editing a data table keeps your place
status: done
priority: high
labels:
    - dashboard
    - datastores
    - ux
created: "2026-12-23T04:00:00Z"
updated: "2026-12-23T04:00:00Z"
---

# Description

Part of the dashboard sweep (FEAT-d7x2qa), with a table of 5,000 rows and one of 40 columns. A click on a cell opened a field without focus, a yes or no and an option were typed by hand, a time was edited as raw ISO, and every edit read the table again from its first page and dropped focus. A search that found nothing said "No rows yet", and a table without rows hid the columns just added to it.

# Acceptance Criteria
- [x] A cell opens with focus and its value selected; Enter saves, Escape gives it back, and focus returns to the cell
- [x] A yes or no and an option are picked from a list; a datetime and a day are edited in a date field
- [x] An edit, an upload, a new row and a delete keep the loaded rows and the scroll position
- [x] Sort, search and filter keep the table on screen while they read
- [x] An empty table shows its columns; a search without a match offers to clear it
- [x] A column has one menu (rename, unique, delete), and rename shows its rule in a dialog
- [x] Adding, renaming, deleting and making unique each say so

# Implementation Plan

# Notes

A changed row stays where it is even when the sort or filter would now place it elsewhere: applying them again is the reader's move. The embedded grid shares all of this.
