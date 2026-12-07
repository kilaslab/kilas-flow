---
id: FEAT-9t0bgz
title: 'Host-event trigger: port titles from the catalogue, readable ports, no Path field'
status: todo
priority: high
labels:
    - packs
    - mitrachat
    - dogfood
parent: EPIC-vyjv20
phase: p1
created: "2026-12-07T07:57:16Z"
updated: "2026-12-07T07:57:16Z"
---

# Problem

A pack trigger with a `hostEvents` catalogue is hard to read and hard to build. Found in the host dogfood of 2026-12-07 with a MitraChat trigger that has three events and a catch-all port:

1. The output ports show the raw event type ("order.paid"), not the catalogue `title` ("Order paid").
2. Four ports on one node overlap, and the labels are cut ("contact.tagg…").
3. A trigger that only receives host events must still declare a webhook route (`internal/nodepack/trigger.go`: "a trigger needs a webhook declaration") and, if the route names one, a `path` parameter (`binds its route to parameter "path", which it does not declare`), and the end user then sees a "Path" field that has no meaning for a host event.
4. The host-event example in `docs/src/content/docs/guides/node-authoring.md` ("Declaring the host's event catalogue") is a `trigger` fragment. It names `pathParameter: "path"` and does not say that the pack must declare a `path` parameter. A pack built from it fails at boot. No guide has a complete host-event pack. (Second check on 2026-12-07: the fragment is not wrong by itself; the missing part is the problem.)

Open decision from FEAT-35y02d, to settle here: the owner wants each host event as its own row in the node picker ("Order paid", "Contact tagged"). Options: a picker entry for each catalogue event that adds the trigger with that event selected, or one pack trigger type for each event.

# Acceptance Criteria

- [ ] Port labels use the catalogue `title`, and the `title` can have a value for each locale.
- [ ] A trigger node with up to eight ports shows each label in full at the default zoom. A screenshot test covers it.
- [ ] A pack trigger can be host-event-only: no webhook route, no `path` parameter, no Path field.
- [ ] The picker decision is recorded and built: the user can add "Order paid" from the picker in one step.
- [ ] The guide has one complete host-event pack, and CI boots it.

# Related Files
- internal/nodepack/nodepack.go
- web/src/lib/components/workflow-editor/
- docs/src/content/docs/guides/node-authoring.md
- docs/src/content/docs/guides/app-events.md
