---
id: BUG-p7c3vm
title: 'Embedded editor and dashboard: twelve small bugs, most of them around a session that ends'
status: done
priority: high
labels:
    - web
    - editor
    - embed
created: "2026-12-26T16:00:00Z"
updated: "2026-12-26T18:00:00Z"
---

# Description

Found by driving the embedded editor from a page on another origin, as a customer of the host does, and the dashboard on narrow, touch and long-running screens.

- A session renewed in the middle of a run ended the run in the editor and told the host that it failed.
- Credentials, runs, trace and data tables read with an ended session stayed empty after the renewal, and a renewal that could not be used took the editor away.
- The host was asked for a session once; when it missed that, never again.
- A session shorter than a minute, or a clock that runs ahead, made the host renew without end.
- `save()` answered `saved: true` when there was nothing to save.
- The chat linked to the run page of the dashboard, inside the host's frame.
- Chromium refused copy and paste in the SDK's frame.
- Moving a step in a narrow editor opened its panel.
- A CSV file larger than 5 MB could not be imported from the dashboard.
- A failed credential test showed on the next credential.
- A date from another year did not show its year.
- The text of "You were signed out" could not be read in the dark theme.

# Acceptance Criteria
- [x] Each has its own commit, and a test that fails without it.
- [x] The whole end-to-end suite passes with all of them, and no visual baseline changes.

# Notes

- A renewed session is warned about at half its life, five seconds at the least; one that looks ended already once a minute (`expiryNoticePlan`). `unauthorized` keeps its ten seconds between two notices across renewals (`unauthorizedNotice`).
- Tests: `e2e/tests/embed-session-renewal.spec.ts`, `embed-chat.spec.ts`, and additions to `credential-form`, `owner-setup`, `datastore-grid` and `canvas-hands-on`; vitest for `follow-run`, `session`, `unauthorized-notice`, `transfer`, `run-words` and `cron-fields`; the SDK's `browser.test.ts`.
