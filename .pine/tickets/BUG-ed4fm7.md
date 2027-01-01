---
id: BUG-ed4fm7
title: The editor cuts, covers or shows what it should not, and a Google key file is not enough
status: done
priority: high
labels:
    - web
    - credentials
created: "2027-01-01T08:20:00Z"
updated: "2027-01-01T08:20:00Z"
---

# Description

Found while the pictures for the docs were taken. At 1040 px the node view was wider than its dialog, and pressing a button in it pushed its left edge out of sight. A run that waits for a form said it waits for a webhook and linked nothing. A node with slots printed its second line over their names, and "embedding" was cut. A Google service account asked for an address that the pasted key file already names, and the key was readable while it was pasted. The private key of JWT Auth lost its line breaks in a one-line field, so the JWT node could not sign with it.

# Acceptance Criteria
- [x] The node view fits at 1040 px: `the node view fits a narrow window`
- [x] The page of a run that waits names what for: the form with its link, the chat with its question, a webhook with its address: `waiting-run.spec.ts`
- [x] A node with slots carries its second line and the run's caption in the tile: `carries its second line and the run caption in the tile`
- [x] A whole JSON key file is enough, in the form and over the API: `TestAWholeJSONKeyFileIsEnoughForAServiceAccount`
- [x] A secret of several lines is drawn as dots and keeps its line breaks: `draws a secret multi-line field as dots`
- [x] An option that no longer applies is called by its name: `calls an option that does not apply by the name it had in the panel`
- [x] Tidy up keeps the names of an agent's tools apart: `leaves room for the names of tiles side by side under an agent`

# Related Files
web/src/lib/components/workflow-editor/node-view.svelte, web/src/lib/components/workflow-editor/run-data-pane.svelte, web/src/lib/components/workflow-editor/canvas-node.svelte, web/src/lib/components/dashboard/execution-detail.svelte, web/src/lib/components/dashboard/credential-field.svelte, internal/credentials/serviceaccount.go, internal/credentials/builtin.go
