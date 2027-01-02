---
id: PERF-m4r8kd
title: The rest of what runs take in memory without being asked
status: done
priority: medium
labels:
    - engine
    - performance
created: "2027-01-01T17:00:00Z"
updated: "2027-01-01T19:00:00Z"
---

# Description

Places that the memory guard of large runs did not see, or saw too late. The worst: a last step that makes tens of thousands of small rows out of rows which went through several steps. Where each comes from is most of its text, and it was let in with a fifth of what its save takes, which could end a small server.

# Acceptance Criteria
- [x] A run whose step can't be saved on this server fails with a message that names the server's memory, and one that would fit alone waits: `TestWhatTheServerHasIsForWhoCannotDoWithout`
- [x] Files go from the disk to a Code step and to a WebAssembly pack without being in the server's memory: `TestAFileIsNotInTheServersMemory`, `TestAPayloadGoesFromItsStoreIntoThePack`
- [x] A picture is in memory once, as the text that the model gets, however often an agent calls it: `TestPicturesOfARequestAreInTheirPlaces`, `TestStepsAskForTheFilesTheySend`
- [x] Gmail needs 1.9 times an attachment and not 5: `TestStepsAskForTheFilesTheySend`
- [x] What an expression may read of an item's files is made when one does: `TestTheFilesOfItemsAreDescribedWhenTheyAreRead`
- [x] Merge by position counts while it works: `TestWhatANodeMakesOfALittleIsCountedWhileItIsMade`
- [x] What stands in for failed items is asked for before it is made: `TestWhatFailedItemsTurnIntoIsAskedForFirst`
- [x] A step that goes on past failures gets what the server has for the items that say so, and no more, which ended a server of 256 MB with 68,000 rows: `TestAFullRunGoesOnPastFailuresThatTheServerHasRoomFor`
- [x] Deleting a tenant stops the process of its community nodes: `TestPurgeStopsTheTenantsProcess`
- [x] A list of many small rows after a long text grows its JSON once: `TestALongTextGrowsOnce`
- [x] What Go takes while the server reads its memory is not taken for memory of others: `TestWhatGoTakesMeanwhileIsNotBesideIt`

# Notes
A CSV file of n rows read again for each of its rows, twice, makes n³ rows: at 256 MB 40 went through and 43 ended the server now and then, at 512 MB 55 and 56. Now 40 and 55 go through as before, and 43 and 56 fail with the message. At 1 GB 68 goes through and 72 fails.

Estimates of such a run are only refused when its last step is done, so that no run that a server takes today is turned away.

Extract From File may keep up to twice what it needs when it began again, but ends right after, so there is nothing to give back.

A Code step that throws and is set to continue, after one that makes n small rows, SQLite: at 128 MB 26,000 go through, as before, and with 28,000 the step before is refused. At 256 MB 64,000 go through and 68,000 fail with the message, where 3 of 8 ended the server. Three such steps in a row ended 128 MB with 22,000 and fail now. Six runs of 20,000 at once on 256 MB, four times: all 24 succeed.

# Related Files
internal/runmemory/runmemory.go
internal/engine/run_memory.go
internal/ai/request_body.go
internal/jsworker/protocol.go
internal/wasmpack/hostcalls_binary.go
nodes/gmail_ops.go
internal/workflow/filemetadata.go
