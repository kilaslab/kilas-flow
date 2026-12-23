---
id: FEAT-kf7k2m
title: 'Kafka Trigger, as a member of a consumer group'
status: done
priority: medium
labels:
    - nodes
    - triggers
created: "2026-12-23T16:30:00Z"
updated: "2026-12-23T19:30:00Z"
---

# Description

A workflow could not start on the messages of a Kafka topic. The trigger is the second handler of `internal/consumer` (FEAT-rq7m4x). It joins a consumer group and commits an offset once the runs before it are stored.

A cluster names the brokers a client connects to, so the outbound policy and the credential's domains are asked at every dial and not only for the credential's own list. What a broker may bring into memory is bounded too: the client library makes room for whatever an answer claims to have, so `internal/kafkaclient/gate.go` measures every answer before the library reads it, and `limits.go` counts what compressed batches expand to.

A group without offsets has no place of its own, and "the newest message" is another one each time. It is committed for every partition before the first message is read. A group another program used can have offsets for some partitions only. The rules for the rest are in one comment in `internal/kafkaclient/start.go`.

# Acceptance Criteria
- [x] Each record is stored once and in the order of its partition, with members joining and leaving, connections cut, the broker restarted and the server killed
- [x] A record stored and not committed comes again and does not run twice within 24 hours
- [x] A new group begins at the next message, or at the oldest, and skips nothing when it restarts before its first commit
- [x] A group with offsets for some partitions runs no old message of the others, and a partition added since the trigger stood loses none of its first ones
- [x] One consumer holds a bounded amount of memory whatever the cluster sends, and all of a process share a budget
- [x] The trigger is out of the group within seconds, also while another member keeps the group from dividing the partitions
- [x] A forbidden broker the cluster advertises, a wrong login, a missing topic, an oversized record and a compression bomb end the subscription with an error that says what to do
- [x] SASL Plain, SCRAM-SHA-256 and SCRAM-SHA-512, TLS with a CA and a client certificate of one's own
- [x] n8n's Kafka Trigger imports if it sets nothing this one does not do
- [ ] Not built: committing when the run ends, schema registries, topic patterns, sending messages
