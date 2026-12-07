---
id: FEAT-nch95r
title: 'Embed chrome for white-label: workflow name, picker order, node names in the locale, attribution'
status: todo
priority: medium
labels:
    - embedding
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p2
created: "2026-12-07T07:57:17Z"
updated: "2026-12-07T07:57:17Z"
---

# Problem

Four chrome details of the embedded editor break the white-label promise. Found in the host dogfood of 2026-12-07 (screenshots `dogfood-embed-light.png` and `dogfood-embed-picker.png` in the session files):

1. The header shows the brand name (`branding.name`), not the name of the workflow. The user cannot see or change the workflow name from the frame.
2. The node picker opens on the "AI" category. The host's own pack category is not first.
3. Under `locale: 'id'` the chrome is Indonesian, but node names and descriptions stay English (built-in nodes and pack nodes).
4. The "Svelte Flow" attribution shows in the canvas corner. The design-system page already sets `proOptions.hideAttribution`; the editor canvas does not. Check the Svelte Flow licence terms before the change and record the result.

# Acceptance Criteria

- [ ] The embed header shows the workflow name, and the user can rename it with the `workflow:write` scope. A host can hide the header name if its own page shows it.
- [ ] A host can set the category order of the picker for a tenant, or the host packs' category is first by default in an embed session.
- [ ] A pack can declare `displayName` and `description` for each locale, and the built-in nodes that the MitraChat storyboard uses have `id` strings. Record the list of nodes.
- [ ] The attribution decision is recorded, and the embed follows it.
- [ ] A screenshot test covers the embed header and the picker under `locale: 'id'`.

# Related Files
- web/src/routes/embed/[id]/+page.svelte
- web/src/lib/components/workflow-editor/
- web/messages/
- internal/nodepack/nodepack.go
