---
id: FEAT-q80xe3
title: 'The node picker offers a vector store for the roles its modes play: Tools slot as a tool, Vector Store slot as a retrieve store'
status: done
priority: low
labels:
    - editor
    - canvas
    - node-picker
    - rag
deps:
    - BUG-w1jp70
parent: EPIC-8rbys7
created: "2026-10-09T13:43:17Z"
updated: "2026-12-15T14:41:20Z"
---

# Description

The node picker decides what to offer for a slot from each node type's STATIC ports (`catalogEntries` in `web/src/lib/workflow-editor/catalog.ts` reads `definition.inputs` / `definition.outputs`). A vector store's ports depend on its mode, so as a type it only ever advertises main in and main out. From a slot "+" a vector store is therefore never offered:

- under an AI Agent's Tools slot (`ai_tool`), although a store in Retrieve as Tool mode is exactly a tool;
- under a Vector Store Tool's Vector Store slot (`ai_vectorStore`), although a store in Retrieve mode is exactly what that slot takes.

The author has to add the store from the general picker, switch its Mode, and drag the wire by hand. n8n's picker offers these stores in every role they play.

# Steps to Reproduce

1. Open a workflow with an AI Agent and a Vector Store Tool.
2. Click the dashed "+" under the Vector Store Tool's Vector Store slot (once the empty-picker bug is fixed), or under the Agent's Tools slot.
3. Look for "Postgres PGVector Store" or "Vector Store".

# Expected

The picker lists a vector store for each role it can play in that slot, labelled by the role ("Postgres PGVector Store (retrieve)", "... (as tool)"), and choosing one adds the store already in that mode and already wired.

# Actual

Neither store is listed for either slot.

# Acceptance Criteria
- [x] The catalogue can offer a node type once per mode that gives it a different port shape, each entry carrying the parameter values that select that mode; or the node-types API serves the resolved ports for a configuration and the picker reads them (decide in the plan, and say why)
- [x] From the Vector Store Tool's Vector Store slot, both stores are offered in Retrieve mode; from an Agent's Tools slot, both are offered in Retrieve as Tool mode; a store is not offered in a mode that does not fit the slot
- [x] The node is created with the mode already set, wired to the slot through the slot "+" flow, and its other ports (embedding) are drawn as the mode resolves them
- [x] The general picker still lists each store once

# Implementation Plan

Depends on the slot "+" fix (the picker must list sub-nodes at all). Two designs to weigh: (a) mode-variant catalogue entries built from each definition's `mode` options plus a per-type table of what ports a mode gives, which mirrors Go and needs the same golden protection `ports.ts` has (`nodes/testdata/ports_for.golden.json` already holds the resolved ports per mode, so the variants can be derived from it in a test); (b) a resolved-ports field on the node-types API, generated from `PortsFor` for each enumerated option, which cannot drift from Go but needs an API change and the generated clients.

# Notes

Found in review of BUG-pc284d (2026-10-09). Related: FEAT-zm3wh2 (retrieve mode and the Vector Store Tool), BUG-pc284d (the canvas resolves ports per mode).

Design (2026-12-15): (a), mode-variant catalogue entries, with no per-type table at all. For a slot "+" (`providesKind`), a type whose static outputs lack the slot's kind is offered once per option of its own `mode` parameter whose resolved ports provide it, judged by `resolvedPorts` (ports.ts) on exactly the node the picker would create (defaults plus the mode); options that resolve the same port shape collapse to one entry. So the only per-type knowledge is the Go mirror ports.ts already has, which ports.golden.test.ts holds to the server; catalog.variants.test.ts additionally holds every variant to `ports_for.golden.json` (each store the golden says becomes a tool or a store is offered for exactly those slots, in the mode Go resolves to that kind, and every mode spelling Go knows lands on one variant or none). (b) would also have needed the API, the generated clients and a per-option resolution on the server for a picker-only concern, while (a) cannot offer a mode the canvas would then draw differently, since the picker and the canvas read the same resolver. Variant rows keep the type's own `displayName` (the node is named after it) and carry the role in `variant.label`, named by the slot kind the variant fits ("(as tool)", "(retrieve)"), so every spelling of a mode Go accepts gets the same label; their row id appends `~<mode>` (URI-encoded), so plain rows keep the id the e2e specs use. A later Mode change strands the slot wire, which `staleConnections` (BUG-qfp7rf) already removes; a test pins that.

# Related Files
- web/src/lib/workflow-editor/catalog.ts — catalogEntries
- web/src/lib/components/workflow-editor/node-picker.svelte
- nodes/rag.go — vectorStorePortsFor
- nodes/testdata/ports_for.golden.json

# Attachments

## Progress (2026-10-09)

Not started; only filed. It stays blocked on BUG-w1jp70 (its dependency), whose catalogue-filter half is already committed (e0a50b4d), so the picker now lists sub-node providers for a slot. What this ticket needs on top of that: a way for `catalogEntries` to offer a type once per mode with the mode's parameter values and resolved ports. `nodes/testdata/ports_for.golden.json` (BUG-pc284d) already holds the resolved ports per mode, so the variants can be derived from it in a test, or from an API field if that route is chosen.
