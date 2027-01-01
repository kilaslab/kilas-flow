---
id: BUG-t3l0nc
title: A message to a polling Telegram Trigger starts one run
status: done
priority: high
labels:
    - nodes
    - webhook
created: "2027-01-01T11:10:00Z"
updated: "2027-01-01T11:10:00Z"
---

# Description

A server that stopped in the middle of a batch had confirmed none of it, so after the restart the whole batch ran again. With several servers on one database, one that did not hear of a new version or of a workflow switched off went on with the old one and dropped the messages it was sent.

# Acceptance Criteria
- [x] A batch that a restart interrupted runs once: `TestABatchThatARestartInterruptedRunsOnce`
- [x] A poller follows what another server published or switched off: `TestAPollerFollowsAVersionPublishedByAnotherServer`, `TestAPollerStopsWhenAnotherServerSwitchedTheWorkflowOff`
- [x] An update that could not be queued is asked for again: `TestAnUpdateThatCouldNotBeQueuedIsAskedForAgain`
