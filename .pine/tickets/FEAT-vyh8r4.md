---
id: FEAT-vyh8r4
title: 'Pack node settings for end users: no type id, no one-option selects, no host credential block'
status: todo
priority: high
labels:
    - packs
    - embedding
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T07:57:16Z"
updated: "2026-12-07T07:57:16Z"
---

# Problem

The settings of a pack node show the pack's internals to the end user of a host product. Seen in the embedded editor in the host dogfood of 2026-12-07 with a MitraChat "Send message" node (screenshot `dogfood-embed-node.png` in the session files):

1. The type id `pack.mitrachat` shows under the node name.
2. "Resource" and "Operation" selects show, each with one option and a raw value ("message", "send"). The canvas subtitle is the raw pair (for the data table node: "row/insert").
3. A "Credential" block with a "Test" button shows for a credential that the host created for the organisation. The user did not make it and cannot repair it.

A MitraChat user must see "Send message", the fields of that action, and nothing else.

# Acceptance Criteria

- [ ] The settings panel hides the type id in an embed session. The dashboard keeps it.
- [ ] A Resource or Operation select with one option does not show. With more than one option, it shows the pack's display names, not the raw values.
- [ ] The canvas subtitle of a pack node uses display names. A pack with one operation shows no subtitle unless the pack sets one (see FEAT-nr5j39).
- [ ] When the session's `allow.credentials` gives exactly one credential of the type that the node needs, the editor attaches it and hides the Credential block. The "Test" button never shows without the scope to manage credentials.
- [ ] When no allowed credential exists, the node shows one plain message, and the editor posts a message to the host page (the contract is in FEAT-dcahs7).
- [ ] A screenshot test covers a one-operation pack node in an embed session.

# Related Files
- web/src/lib/components/workflow-editor/
- internal/nodepack/nodepack.go
- docs/src/content/docs/guides/build-nodes-for-your-api.md
