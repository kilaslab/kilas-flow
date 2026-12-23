---
id: FEAT-evstrm
title: 'Live updates: an endpoint keeps a page connected, and any workflow sends to it'
status: done
priority: high
labels:
    - nodes
    - endpoints
created: "2026-12-23T17:20:00Z"
updated: "2026-12-23T18:40:00Z"
---

# Description

An app whose backend is made of workflows had no way to tell an open page that
something changed: an order's status, a notification, progress. It had to ask again
every few seconds. Server-sent events are enough for that; anything two-way is not
wanted now.

# Acceptance Criteria
- [x] Respond to Webhook answers with **Event stream** on a channel; the run ends and the connection stays. The workflow decides who may listen, so nothing is open by default.
- [x] **Send Event** sends one event for each item to a channel, from any workflow.
- [x] A channel is one tenant's. An embed session or a key that has one workflow has no channels.
- [x] Works on the durable, the automatic and the fast path, with the worker in another process, and between several servers on PostgreSQL.
- [x] Nothing sent after the page's `open` is lost. A process that no longer hears the others ends its streams.
- [x] A slow listener is let go; streams are limited, kept alive, closed after an hour and at a stop, and recorded once in the request log when they open.
- [x] The OpenAPI document, the docs, the catalogue, the skill and the Indonesian editor texts.

# Decisions
- **The Respond node opens the stream, not a trigger or a setting.** The login check stays where the rest of the workflow's is.
- **Nothing is stored and nothing is replayed.** The page loads the state on every `open`, which it has to do anyway after being offline. A replay would need a history for each channel and still not cover a longer absence.
- **Its own notification channel** (`<prefix>event_streams`). The events of runs are a view of something stored and may be dropped when the relay is behind; these may not.
- **The node waits for the database to take the notification** and fails when it does not, instead of losing an event unseen.
- **64 KB for an event**, cut into notifications of under 8,000 bytes that travel in one transaction.
- **The limits are constants**: 2,000 streams for a tenant and 5,000 in a process.

# Not done
- A stream does not end when its login expires; it does after an hour at the most.
- No metric for open streams.
