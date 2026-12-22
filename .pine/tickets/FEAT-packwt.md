---
id: FEAT-packwt
title: 'A pack operation that asks and waits for the answer'
status: done
priority: high
labels:
    - embedding
    - nodes
created: "2026-12-22T14:55:00Z"
updated: "2026-12-22T15:20:00Z"
---

# Description

A host whose workflows talk to people needs a node that asks and goes on with
the answer. With what a pack could say it took two nodes: a request that carries
`$execution.resumeUrl` in a hand-filled field, and a Wait set to resume on a
webhook, whose output wraps the answer in headers, query and body. An author who
forgets the first half has a run that waits for ever.

# Acceptance Criteria
- [x] An operation with `wait` sends the resume URL, suspends on a 2xx and outputs the posted JSON object as one item.
- [x] A body that is no object is refused with 400 without spending the URL.
- [x] Several items, an agent's tool call, a called workflow, a missing or relative resume URL and a bad limit are refused before the request goes.
- [x] Survives a restart: the answer may reach another process.
- [x] Pack linter names an unknown field and an impossible combination.
- [x] `label` on resources and operations.

# Decisions
- **A wait mode of its own (`callback`)** rather than `webhook`: the output differs, and the resume handler has to know which to build from the wait row alone.
- **A resume URL per question** (review), not the run's own. That one is shared by every node up to the next wait, so an answer to a question that went out and then failed on our side was taken as the answer to the next.
- **The question's URL is derived per step** from a secret of the run's leg, so a retry of the same node repeats its request instead of asking a second question whose answer nobody waits for.
- **Only the status of the request counts** (review): a 2xx with any body is asked, a redirect or a 304 is not.
- **The response to the request is dropped.** Keeping it would mean storing it with the wait and merging two objects whose keys nobody coordinated.
- **An unanswered wait fails the run**, like a webhook wait. The service knows why there is no answer, so it is the one to send "expired" as an answer.
- **`seconds` reads declared defaults**, so a parameter the author never touched counts.
