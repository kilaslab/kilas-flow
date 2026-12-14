---
id: FEAT-n7ytpe
title: 'Embed sessions: a host-declared node-type allow-list (allow.nodeTypes)'
status: done
priority: high
labels:
    - embedding
    - security
parent: EPIC-7c3ry9
created: "2026-12-14T20:58:00Z"
updated: "2026-12-14T21:05:00Z"
---

# Description

A SaaS host embedding the editor needs to decide which steps its customers may build with: most will not hand a free Code node or an HTTP Request to every end user. Until now an embed session saw the tenant's whole catalogue, and the only bound on a document was what it references (credentials, data tables, sub-workflows), not which node types it holds. n8n offers this only instance-wide (`NODES_EXCLUDE`); a per-session list is what an embedding host needs, because plans and customers differ.

# Acceptance Criteria
- [x] `POST /embed-sessions` takes `allow.nodeTypes`: exact types or a prefix ending in `*`, at most 100, validated at mint (422 on an empty list or a malformed entry)
- [x] The list travels in the signed token; without it a session keeps the whole catalogue (tokens minted before the field keep working)
- [x] `GET /node-types` for such a session lists only the allowed types, so the picker never offers a node a save would refuse
- [x] A save, publish, restore or run of a document holding another type answers 403 naming the node (the same check every other confinement rule goes through)
- [x] The published revision's own types and the sticky note are always allowed, so the owner's document saves back
- [x] Docs (embed-sessions guide, embedding guide, refusal-text table), API reference, SDK types and both CHANGELOGs

# Notes

The list restricts rather than grants, so its union semantics are the reverse of the id kinds: a side with no list is the whole catalogue. The mint sets it explicitly after the union for that reason.
