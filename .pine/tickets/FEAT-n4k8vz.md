---
id: FEAT-n4k8vz
title: 'An endpoint left on Automatic runs in the process that took the request'
status: done
priority: high
labels:
    - engine
    - performance
created: "2026-12-23T02:40:00Z"
updated: "2026-12-23T02:40:00Z"
---

# Description

A request to an endpoint cost 38 database statements before its workflow had done anything, because its run was queued, claimed, traced node by node and settled like one nobody waits for. Most of that buys nothing while the run has only read: its caller is still there and asks again.

# Acceptance Criteria
- [x] The run starts in the receiving process and shares the workers' places
- [x] It is stored, running and under a lease, before the first node that may have an effect, and before an answer that leaves such a node to run; when it cannot be stored, that node does not run
- [x] Nodes are harmless only by a list; everything else counts as having an effect
- [x] Killed, it is run again by a worker once the lease ends; a process that lost the lease stops and overwrites nothing
- [x] No free place, a tenant with a cap, a workflow that may wait, a signed or named delivery: queued as before
- [x] The stored run, usage, notifications and error workflows equal those of a queued run
- [x] A run that takes a second is stored and followed live, and can be cancelled from any process
- [x] A stop finishes or cancels and records every run
- [x] A changed route, credential or variable holds from the next request on in this process, within two seconds in another
- [x] Tested on SQLite and PostgreSQL

# Notes

What gets weaker, by name: the record of a run that only read is written up to 0.2 seconds after its answer, so a crash can lose it. The run itself changed nothing.
