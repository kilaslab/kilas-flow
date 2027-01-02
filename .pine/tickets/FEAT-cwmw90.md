---
id: FEAT-cwmw90
title: Expose a workflow's webhook URLs through the API (GET /workflows/{id}/webhooks)
status: done
priority: medium
created: "2026-09-20T00:50:48Z"
updated: "2026-09-20T05:55:10Z"
---

# Description

# Acceptance Criteria
- [ ] Define acceptance criteria

# Implementation Plan

# Notes

# Related Files

# Attachments

## Duplicate 2026-09-20

Flagged by `BUG-vzzkg3`: this ticket and `FEAT-77rveq` describe the same deliverable — exposing a
workflow's minted webhook addresses over `GET /workflows/{id}/webhooks`. Keep one; the other
should be closed. Recommendation: keep the one already in progress.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-20.

- Base: `677010c9` (last commit at or before ticket created 2026-09-20)
- Commits (2):
  - `0cb9eeea` — EPIC-87t47t FEAT-2mth85 FEAT-41m8dj FEAT-ds4e0m FEAT-adyeh0: the live-backend e2e suites
  - `31c424f8` — chore(pine): file editor-loop, conditions-coercion, paging and follow-up tickets
