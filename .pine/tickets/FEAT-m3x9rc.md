---
id: FEAT-m3x9rc
title: UI sweep 4, what a person meets after the first workflow
status: in_progress
priority: high
created: "2027-01-01T10:30:00Z"
updated: "2027-01-01T10:30:00Z"
---

# Description

Found by using the dashboard as a new and as a daily user (Jan 1 2027).

# Acceptance Criteria
- [x] New credential asks for the type first, names itself, and the caret starts at the key
- [x] An address of the server's own network is refused with the setting that allows it
- [x] A failed run opens on the step that failed
- [ ] "Test run" is a switch named Test mode, offered where it changes what a run does
- [ ] With autosave, a panel asks for a save only when the save is overdue
- [ ] The generated REST API workflow draws no step on top of another
- [ ] The API page says when routes ask for a key and there is none
- [x] A new data table opens; its column types read in everyday words, with the API's name beside them
- [ ] A Schedule step says whose clock its hours are on, and a new one takes the adder's zone
- [x] The overview says why each recent run failed (`recentFailures[].error`)
- [x] The schedule form offers the common schedules without cron
- [ ] A vector store with Rerank results on has its Reranker slot in the editor, and its slots' names are whole

# Related Files

- internal/safehttp/safehttp.go
- internal/endpointcrud/endpointcrud.go
- web/src/lib/components/dashboard/credential-editor.svelte
- web/src/lib/workflow-editor/test-mode.ts
