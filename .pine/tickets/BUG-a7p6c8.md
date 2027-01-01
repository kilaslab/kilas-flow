---
id: BUG-a7p6c8
title: Embed credential listing leaks other credentials' names and ids through the paging cursor
status: done
priority: low
labels:
    - security
    - credentials
    - embedding
parent: EPIC-brpz48
created: "2026-09-25T12:48:09Z"
updated: "2026-09-25T14:09:37Z"
---

# Description

`List` filters rows after the store has built the page, but still returns `page.NextCursor` (internal/api/handlers/credentials.go:231-249). That cursor is `base64(name\x00id)` of the last unfiltered row (internal/repository/credentials.go:240-259). With `limit=1`, an embed guest can page through and decode every credential name and id in the tenant.

# Acceptance Criteria
- [x] Filter before paging, or build the cursor only from rows the caller may see.
- [x] A test pages with `limit=1` as an embed session and sees no foreign name or id.

## Fix (2026-09-25)

Merged (branch commit 45abf58). The repository listing restricts to the granted ids in the query (Restricted, IDs) before the page and its cursor are built; an empty grant lists nothing; the old post-filter stays as a second fence. Tests: credentials_pagination_test.go (limit=1 walk as an embed session sees no sibling name or id in rows or decoded cursors), credentials_page_test.go. Review: clean.

## Work Evidence

Closed by `pine close --evidence` on 2026-09-25.

- Base: `0cfddd40` (last commit at or before ticket created 2026-09-25)
- Commits (4):
  - `351fed4c` — merge: a granted credential cannot be sent to a host its holder chooses, and an embed listing names only granted credentials (BUG-xkz7qx, BUG-a7p6c8)
  - `698c3ebf` — merge: main into BUG-xkz7qx and BUG-a7p6c8
  - `45abf58d` — BUG-a7p6c8: an embed session's credential listing and its paging cursor name only the credentials the session was granted
  - `506d1d87` — chore(pine): EPIC-brpz48 files the credential audit and live-test findings
