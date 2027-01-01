---
id: BUG-h7t2km
title: 'A large run can stay in the queue for half a minute with all memory free'
status: done
priority: high
labels:
    - engine
created: "2027-01-01T12:20:00Z"
updated: "2027-01-01T12:45:00Z"
---

# Description

A large run that finds no memory goes back to the queue and waits until it is told that there is room. The room is told to as many at once as fit, the one that waited for longest first. One of them may not wait any more: another worker can take it in the moment between its return to the queue and the note that it waits, and so can another process. Then the room was told to nobody, and the next one heard of it only when some other run took or gave back memory. On a server with nothing else to do that was after half a minute, when room is made for who waited for long.

It showed as a rare red `TestRunsThatGoOnAskForWhatTheirDataTakes`.

# Acceptance Criteria
- [x] Where somebody is told and others wait, the room is looked at again a moment later
- [x] A test has another worker take the run in that moment, and fails without the fix
- [x] A test of this kind that gives up says what every run, the memory, the places and the leases are at

# Related Files
internal/runmemory/room.go, internal/engine/admission.go
