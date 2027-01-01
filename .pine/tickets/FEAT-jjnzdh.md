---
id: FEAT-jjnzdh
title: Editor autosaves the draft once edits pause
status: testing
priority: medium
created: "2027-01-01T07:32:56Z"
updated: "2027-01-01T07:40:00Z"
---

# Description

The dashboard editor saved only on Save / ⌘S, so a forgotten save lost the
edits on reload. It now saves the draft by itself 1.5 s after the last edit
(`Autosave` in web/src/lib/workflow-editor/autosave.ts, wired in
workflow-editor.svelte behind an `autosave` prop that only the dashboard page
sets; the embedded editor keeps saving in its host's hands).

Production: each save is a new revision. On an active workflow it is a draft —
`activeVersion` stays the published revision and the editor shows "Saved, not
live yet" with Publish changes — so autosave never changes what runs.

It waits while a sticky note is being written, while a save is in flight, on a
read-only or preview canvas, and while a conflict banner is open. A draft the
server refused (409, 422) is not sent again until the next edit.

# Acceptance Criteria
- [x] An edit saves by itself after the pause; reload keeps it
- [x] Typing in a field makes one revision, not one per key
- [x] Active workflow: live revision unchanged, latest is the draft, banner offers Publish changes
- [x] A 409 is sent once, then the conflict banner waits for the user
- [x] Unit tests for the scheduler (autosave.test.ts)
- [x] The e2e specs that touch saving pass (81, with TZ=UTC: the two schedule-form specs assume a UTC machine)
- [x] The leave dialog keeps autosave waiting; Leave without saving saves nothing (new e2e test)
- [x] A draft refused by any save (manual, autosave, signed out) is not sent again until the next edit

# Related Files

- web/src/lib/workflow-editor/autosave.ts
- web/src/lib/workflow-editor/autosave.test.ts
- web/src/lib/components/workflow-editor/workflow-editor.svelte
- web/src/routes/(dashboard)/app/workflows/[id]/+page.svelte

# Notes

Review round (code-reviewer): a refused draft was sent twice because the
editor's effect rescheduled during the in-flight save; the leave dialog let the
pending timer save behind it. Both fixed with tests. Also found by e2e: after a
manual save refused for a signed-out session, autosave saved the draft on its
own; `save()` now tells the autosaver about every refusal.

Each autosave is a revision, so version history grows faster than with manual
saves. Coalescing revisions on the server is a separate change.
