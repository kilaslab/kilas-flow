---
id: FEAT-ayb99h
title: 'React and Vue wrappers for the embed SDK'
status: done
priority: medium
labels:
    - embedding
    - sdk
parent: EPIC-7c3ry9
created: "2026-12-14T18:07:21Z"
updated: "2026-12-15T07:00:00Z"
---
# Description

Hosts mount the editor with `@kilaslab/flow-sdk`'s `mount`, `mountExecutions` and the host-event API, which are framework-neutral. Most SaaS front ends are React or Vue, and every one of them writes the same wrapper: mount on effect, unmount on cleanup, forward events as props/callbacks, refresh the embed token before it expires. Shipping that wrapper is the cheapest adoption win left for embedding.

# Acceptance Criteria
- [x] `@kilaslab/flow-react`: `<KilasFlowEditor>` and `<KilasFlowExecutions>` with typed props for the mount options and callbacks for every SDK event; unmounts cleanly under StrictMode.
- [x] `@kilaslab/flow-vue`: the same two components for Vue 3.
- [x] Both live in this repository as workspace packages, built and tested in CI next to the SDK; no publish until the owner releases.
- [x] The embedding guide shows both, next to the plain SDK example.

# Progress

2026-12-14: `sdk-react/` and `sdk-vue/` added as standalone pnpm projects that
link `../sdk`, with one shared `src/core.ts` (`make wrappers-core-check`).
Session swap in place, pre-handshake session handover, deduplicated
`refreshSession`, StrictMode-safe unmount; 13 React and 8 Vue tests, CI job
"React and Vue wrappers". Left for the owner: publishing (release workflow and
npm names), which is why the ticket stays in progress rather than done.

# Notes

Closed 2026-12-15: all four criteria are met (#125). Publishing the two packages to npm belongs to the release, FEAT-s9hn2f, which is the owner's call.
