---
id: BUG-k4p9xd
title: 'Many connections at once take all memory of a small server'
status: done
priority: high
labels:
    - reliability
    - small-servers
    - http
created: "2027-01-01T15:00:00Z"
updated: "2027-01-01T15:00:00Z"
---

# Description

Every connection with a request takes some 48 KB, whatever waits in line behind it: its goroutine and the buffers that Go has for it. On a server with 128 MiB, 1,000 senders with 15 KB each took more than there is, and the system ended the server.

Refusing them costs more than it saves: a sender that comes back at once takes the time of those who are served.

# Acceptance Criteria
- [x] While memory is short, requests that start a run wait before anything is done for them, in the order they came
- [x] Nobody is refused for it
- [x] Health checks and the dashboard don't wait behind them
- [x] If the connections alone are too many, the next ones wait with the system, and kept connections end with their answer meanwhile
- [x] One goes on now and then whatever takes the memory, so nobody waits for good
- [x] A server whose memory nothing limits takes requests as before

# Related Files
internal/inbound/crowd.go, internal/runmemory/outside.go, internal/api/server.go
