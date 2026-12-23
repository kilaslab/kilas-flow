---
id: FEAT-rq7m4x
title: 'RabbitMQ Trigger, on a service that keeps message consumers running'
status: done
priority: medium
labels:
    - nodes
    - triggers
created: "2026-12-23T16:00:00Z"
updated: "2026-12-23T20:00:00Z"
---

# Description

A workflow could not start on the messages of a broker its owner already runs: every trigger was called over HTTP or looked at intervals. A consuming trigger holds a subscription open, so it needs one owner among all processes, a way to give messages back, and a rule for when a message may be acknowledged.

`internal/consumer` is that service, and the RabbitMQ Trigger its first handler. A trigger is a row of `poll_cursors` without a next poll, which no poller claims, an older binary's included, so there is no migration. A message is acknowledged once its run is stored, with the claim webhook deliveries use, so a message with an ID that comes again does not run twice.

The client library trusts its broker: it buffers whatever it is sent and panics on a frame it does not expect, on a goroutine of its own. A broker is a host a tenant names, so `internal/rabbitmq` reads the frames first and refuses what was not agreed.

# Acceptance Criteria
- [x] One consumer per trigger among all processes; taken over at once after a clean stop, after 30 seconds when a process dies
- [x] Each message runs once and in order; nothing is lost when the server is killed, the broker restarts or the connection is cut
- [x] A new version, a deactivation, another node type and an edited or deleted credential take effect while it runs
- [x] A full queue, a message that is too large, a wrong login and a missing queue are logged, and lose nothing
- [x] The outbound policy and the credential's domains hold at every connection; changing the host asks for the password again
- [x] Limits per workspace and per process
- [x] n8n's RabbitMQ Trigger imports if it asks for nothing this one does not do
- [x] A message that cannot be taken costs only itself: a quorum queue does not drop the ones behind it, and what only a person can fix is tried slowly
- [x] A run is stored only while its trigger's row and lease are this process's: a tenant can be purged under a backlog, and a process that stood still runs nothing twice
- [x] What messages take of the memory is bounded for the process and per workspace, by `webhook.max_body_bytes` for one
- [x] A trigger stops when its node is denied to its workspace
- [ ] Not built: acknowledging when the run ends, binding a queue, content as a file, a client certificate
