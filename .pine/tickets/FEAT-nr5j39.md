---
id: FEAT-nr5j39
title: 'Pack nodes: canvas icon and subtitle from the selected loadOptions option'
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

The owner wants each MitraChat agent to have its own living icon, and the workflow node of that agent to show the same icon (2026-12-07). A pack node icon is fixed for the node type today (`icon` in `pack.json`). One "MitraChat agent" node type with an agent picker cannot show a different icon for each selected agent.

Add a way for a pack node to take its canvas icon and label from the selected option of a `loadOptions` parameter. The icon rules of the node authoring guide (refusals for unsafe icons) apply to these icons too, because the editor renders them in a customer page.

# Acceptance Criteria

- [ ] A pack parameter with `loadOptions` can return an icon for each option.
- [ ] A pack node can declare that its canvas icon and subtitle follow the selected option of one parameter.
- [ ] An unsafe icon from an option is refused with the same rules as a pack icon.
- [ ] The node picker shows the node type icon; the canvas shows the option icon after the user selects one.
- [ ] The node authoring guide documents the feature.

# Related Files
- docs/src/content/docs/guides/node-authoring.md
- packs/
