---
id: FEAT-ayb99h
title: 'React and Vue wrappers for the embed SDK'
status: todo
priority: medium
labels:
    - embedding
    - sdk
parent: EPIC-7c3ry9
created: "2026-12-14T18:07:21Z"
updated: "2026-12-14T18:07:21Z"
---
# Description

Hosts mount the editor with `@kilaslab/flow-sdk`'s `mount`, `mountExecutions` and the host-event API, which are framework-neutral. Most SaaS front ends are React or Vue, and every one of them writes the same wrapper: mount on effect, unmount on cleanup, forward events as props/callbacks, refresh the embed token before it expires. Shipping that wrapper is the cheapest adoption win left for embedding.

# Acceptance Criteria
- [ ] `@kilaslab/flow-react`: `<KilasFlowEditor>` and `<KilasFlowExecutions>` with typed props for the mount options and callbacks for every SDK event; unmounts cleanly under StrictMode.
- [ ] `@kilaslab/flow-vue`: the same two components for Vue 3.
- [ ] Both live in this repository as workspace packages, built and tested in CI next to the SDK; no publish until the owner releases.
- [ ] The embedding guide shows both, next to the plain SDK example.
