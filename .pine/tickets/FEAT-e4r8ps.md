---
id: FEAT-e4r8ps
title: A page that cannot be opened says why and finds its way back
status: done
priority: high
labels:
    - ui
    - embed
    - approvals
    - i18n
created: "2026-12-23T02:40:00Z"
updated: "2026-12-23T03:00:00Z"
---

# Description

A click while the server restarted ended on "500 Internal Error" in the corner of an empty page, with no navigation, and stayed there. Unknown addresses showed a bare "404". The approval page led with internal ids and showed raw server text. An embedded editor that could not load had no way to try again, and kept its "session expired" error after the host had renewed the session.

# Acceptance Criteria
- [x] An unreachable server is named, the navigation stays, and the page that was asked for opens by itself once the server answers
- [x] An unknown address has a title, a sentence and a way back, in both languages
- [x] "Failed to fetch" and errors of the app's own code never reach a person
- [x] The approval page says what is asked and until when, in the reader's language, and offers a retry only where it can help
- [x] An embedded editor can load again by hand, and does by itself on a renewed session
- [x] An embedded frame opens in the theme its host named last, and focus returns to the run a trace was opened from
- [x] A slow first load shows that something is coming

# Implementation Plan

# Notes

The error pages are part of the entry bundle (SvelteKit loads the root one at start), so they show even when nothing can be fetched any more.
