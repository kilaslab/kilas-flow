---
id: FEAT-7qyqv4
title: 'Embedded editor: show that the saved draft is not the live version, and offer Publish'
status: todo
priority: high
labels:
    - embedding
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T07:57:16Z"
updated: "2026-12-07T07:57:16Z"
---

# Problem

A user of an embedded editor edits an active workflow and sees "All changes saved" and "Active". The change does not run. Events and webhooks run the published revision until the new revision is published (`POST /workflows/{id}/versions/{versionId}/publish`).

Found in the host dogfood of 2026-12-07: a corrected "Send message" node was saved, the next `order.paid` event ran the old revision, and nothing in the header said so. A publish control exists in the version panel (`web/src/lib/components/workflow-editor/version-panel.svelte`, `canPublish`). It needs the `workflow:publish` scope, and the save state in the header does not point to it. The dogfood session did not check the panel with that scope: do that first.

The MitraChat storyboard (FEAT-35bf3e) has only "Save" and an "Active" switch. The product and the storyboard must agree on one model.

# Decision needed (PO recommendation first)

1. **Keep draft and live separate, and show it.** The header shows "Unpublished changes" with a "Publish" button when the saved draft is newer than the live revision. The storyboard gets the Publish step.
2. A host option `publishOnSave` for the embed: each save of an active workflow publishes. Simpler for the user, but a half-finished edit goes live.

# Acceptance Criteria

- [ ] The version panel is checked in an embed session with and without `workflow:publish`. The result is written here.
- [ ] The decision is recorded.
- [ ] With the selected model, a user of the embed can tell from the header alone whether the saved workflow is the one that runs.
- [ ] A session without `workflow:publish` sees a plain message that says who can publish, not a missing control.
- [ ] The texts exist in `en` and `id`.
- [ ] An e2e test covers: edit an active workflow, save, see the state, publish, and the next run uses the new revision.
- [ ] FEAT-35bf3e has the same model in the storyboard.

# Related Files
- web/src/lib/components/workflow-editor/workflow-editor.svelte
- web/src/lib/components/workflow-editor/version-panel.svelte
- web/src/routes/embed/[id]/+page.svelte
- docs/src/content/docs/guides/embedding.md
