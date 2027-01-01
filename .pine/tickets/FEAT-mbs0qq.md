---
id: FEAT-mbs0qq
title: Collapsible left app sidebar
status: done
priority: medium
parent: EPIC-8n8aq8
created: "2026-09-13T12:36:42Z"
updated: "2026-09-13T13:01:45Z"
---

# Description

# Acceptance Criteria
- [ ] Define acceptance criteria

# Implementation Plan

# Notes

# Related Files

# Attachments

## Goal
Make the left dashboard sidebar collapsible (icon-rail / fully collapse) like n8n, so the workflow canvas gets more width.

## Acceptance
- Toggle control to collapse/expand left nav (persist preference in localStorage).
- Collapsed: icons-only rail (~48–56px) or fully hidden with a reopen control.
- Expanded: current labeled nav.
- Keyboard/accessible; no layout break on workflow editor or other dashboard pages.
- Dark brand kept.

## Hints
- Likely: `web/src/routes/(dashboard)/+layout.svelte`, `web/src/lib/components/dashboard/dashboard-nav.svelte`

## Work Evidence

Closed by `pine close --evidence` on 2026-09-13.

- Base: `75d0441e` (last commit at or before ticket created 2026-09-13)
