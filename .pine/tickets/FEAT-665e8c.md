---
id: FEAT-665e8c
title: 'Pack nodes: host-supplied notice on a node (agent also answers on this channel)'
status: todo
priority: medium
labels:
    - packs
    - editor
    - mitrachat
parent: EPIC-vyjv20
phase: p2
created: "2026-12-07T03:31:07Z"
updated: "2026-12-07T07:57:33Z"
---

# Description

The owner decided on 2026-12-07 that the trigger "Message received" is available in the node picker, with a warning when an agent also answers on the same channel. Only the host knows if an agent is active on a channel. KilasFlow has no way for a host to show a warning on a node.

Add a host-supplied node notice: a pack node declares a check (an HTTP call to the host API with the node parameters), and the editor shows the returned notice on the node and in its inspector. The notice does not block save or activation.

# Acceptance Criteria

- [ ] A pack node can declare a notice check that the editor calls when the node parameters change.
- [ ] The editor shows the notice text on the node and in the inspector, with a warning style.
- [ ] A failed or slow check shows no notice and does not block the editor.
- [ ] The notice text is rendered as text only (no markup).
- [ ] The node authoring guide documents the feature.

# Related Files
- docs/src/content/docs/guides/node-authoring.md
