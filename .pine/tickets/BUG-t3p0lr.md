---
id: BUG-t3p0lr
title: A Telegram Trigger that polls goes on after a restart of the server
status: done
priority: high
labels:
    - nodes
    - webhook
created: "2027-01-01T07:45:00Z"
updated: "2027-01-01T07:45:00Z"
---

# Description

A Telegram Trigger with Delivery set to Polling stopped for good when the server was restarted, while its workflow went on showing as active.

# Acceptance Criteria
- [x] Every poller of an active workflow starts again with the server, where it left off: `TestAPollerGoesOnAfterARestart`
- [x] A failed read of the triggers does not stop the server from starting
