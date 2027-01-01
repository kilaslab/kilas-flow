---
id: BUG-r2v6kd
title: 'A run that was put back twice may not be told that there is memory'
status: done
priority: medium
labels:
    - reliability
    - engine
created: "2027-01-01T17:30:00Z"
updated: "2027-01-01T17:40:00Z"
---

# Description

A large run that finds no memory goes back to the queue and is noted, and so is whom to tell once there is room. If another worker takes it and puts it back just between the two, the first worker tells the older note. The run is left out of claims in this process then, until room is made for it after half a minute. Found by reading, never seen.

# Acceptance Criteria
- [x] The run is looked up by its ID when there is room
- [x] The docs say that more than 0.2 seconds of run history can be lost in a crash while the database falls behind

# Related Files
internal/engine/admission.go
